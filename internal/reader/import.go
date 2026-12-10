package reader

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

const MaxBookBytes = 16 << 20
const maxBookText = 24 << 20
const maxChapters = 2000
const maxChapterText = 380000
const maxArchiveEntries = 12000
const maxEPUBTokens = 250_000

func ParseFile(filename string, data []byte) (Book, error) {
	return ParseFileContext(context.Background(), filename, data)
}

func ParseFileContext(ctx context.Context, filename string, data []byte) (Book, error) {
	if err := ctx.Err(); err != nil {
		return Book{}, err
	}
	if len(data) == 0 || len(data) > MaxBookBytes {
		return Book{}, fmt.Errorf("%w：文件需小于 16 MiB", ErrInvalid)
	}
	name := path.Base(filename)
	ext := strings.ToLower(path.Ext(name))
	base := label(strings.TrimSuffix(name, path.Ext(name)), "未命名书籍", 120)
	switch ext {
	case ".txt":
		return parseTXT(ctx, base, data)
	case ".epub":
		return parseEPUB(ctx, base, data)
	default:
		return Book{}, fmt.Errorf("%w：仅支持 TXT 和 EPUB 文件", ErrInvalid)
	}
}

func label(input, fallback string, max int) string {
	input = strings.Join(strings.Fields(input), " ")
	if input == "" {
		return fallback
	}
	r := []rune(input)
	if len(r) > max {
		return string(r[:max])
	}
	return input
}

var heading = regexp.MustCompile("^(第[ 　]*[一二三四五六七八九十百千万零〇两0-9０-９]+[ 　]*[章节卷回部集节篇][ 　]*.{0,45}|[序楔尾]章|引子|序言|Chapter[ ]+[0-9]+.{0,45})$")

func parseTXT(ctx context.Context, title string, data []byte) (Book, error) {
	if err := ctx.Err(); err != nil {
		return Book{}, err
	}
	if !utf8.Valid(data) {
		decoder := transform.NewReader(bytes.NewReader(data), simplifiedchinese.GB18030.NewDecoder())
		decoded, err := io.ReadAll(io.LimitReader(sourceDocumentReader{ctx, decoder}, maxBookText+1))
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Book{}, ctxErr
		}
		if len(decoded) > maxBookText {
			return Book{}, fmt.Errorf("%w：解码后正文超过 24 MiB", ErrInvalid)
		}
		if err != nil || bytes.ContainsRune(decoded, '\uFFFD') {
			return Book{}, fmt.Errorf("%w：请使用 UTF-8 或 GB18030 编码", ErrInvalid)
		}
		data = decoded
	}
	if len(data) > maxBookText {
		return Book{}, fmt.Errorf("%w：解码后正文超过 24 MiB", ErrInvalid)
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return Book{}, fmt.Errorf("%w：不能读取这个 TXT，建议转换为 UTF-8", ErrInvalid)
	}
	text := strings.ReplaceAll(strings.TrimPrefix(string(data), "\uFEFF"), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if strings.TrimSpace(text) == "" {
		return Book{}, fmt.Errorf("%w：TXT 没有正文", ErrInvalid)
	}
	var chapters []Chapter
	var body strings.Builder
	partTitle := ""
	hasBody := false
	flush := func() {
		title := partTitle
		if title == "" {
			title = "正文"
		}
		chapters = append(chapters, splitText(title, strings.TrimSpace(body.String()))...)
		body.Reset()
		hasBody = false
	}
	lineCount := 0
	for line := range strings.SplitSeq(text, "\n") {
		lineCount++
		if lineCount%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return Book{}, err
			}
		}
		line = strings.TrimSpace(line)
		if len(line) <= 180 && heading.MatchString(line) {
			if hasBody {
				flush()
			} else if partTitle != "" {
				// Keep volume and section headings at the start of the chapter.
				body.WriteString(partTitle)
				body.WriteByte('\n')
			}
			partTitle = line
		} else if line != "" || hasBody {
			hasBody = true
			body.WriteString(line)
			body.WriteByte('\n')
		}
		if len(chapters) > maxChapters {
			return Book{}, fmt.Errorf("%w：章节数超过上限", ErrInvalid)
		}
	}
	if hasBody {
		flush()
	} else if len(chapters) == 0 {
		chapters = splitText("正文", text)
	} else if partTitle != "" {
		// A heading at EOF still belongs to the imported text.
		body.WriteString(partTitle)
		flush()
	}
	if len(chapters) > maxChapters {
		return Book{}, fmt.Errorf("%w：章节数超过上限", ErrInvalid)
	}
	return Book{Title: title, Format: "TXT", Chapters: chapters}, nil
}

func splitText(title, text string) []Chapter {
	var out []Chapter
	for len(text) > maxChapterText {
		p := strings.LastIndexByte(text[:maxChapterText], '\n') + 1
		if p < maxChapterText/2 {
			p = maxChapterText
			for p > 0 && !utf8.RuneStart(text[p]) && maxChapterText-p < utf8.UTFMax-1 {
				p--
			}
			if p <= 0 || !utf8.RuneStart(text[p]) {
				p = maxChapterText
			}
		}
		out = append(out, Chapter{Title: title, Text: strings.TrimSpace(text[:p])})
		text = text[p:]
	}
	if trimmed := strings.TrimSpace(text); trimmed != "" {
		out = append(out, Chapter{Title: title, Text: trimmed})
	}
	if len(out) > 1 {
		for i := range out {
			out[i].Title = fmt.Sprintf("%s · %d", title, i+1)
		}
	}
	return out
}

var xmlEncodingAttr = regexp.MustCompile(`(?is)\A\s*<\?xml\b[^>]*\bencoding\s*=\s*["']([A-Za-z0-9._-]+)["']`)

func decodeXML(raw []byte, dst any) error {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.CharsetReader = charset.NewReaderLabel
	return dec.Decode(dst)
}

func sanitizeUTF8(s string) string {
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", "")
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	return s
}

func decodeEPUBXHTML(ctx context.Context, raw []byte, maxBytes int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	contentType := "application/xhtml+xml"
	explicit := false
	head := raw[:min(len(raw), 256)]
	if m := xmlEncodingAttr.FindSubmatch(head); len(m) == 2 {
		enc := strings.ToLower(string(m[1]))
		if enc == "utf-8" || enc == "utf8" {
			return raw, nil
		}
		contentType = "application/xhtml+xml; charset=" + string(m[1])
		explicit = true
	}
	hasBOM := bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) ||
		bytes.HasPrefix(raw, []byte{0xFE, 0xFF}) ||
		bytes.HasPrefix(raw, []byte{0xFF, 0xFE})
	if !explicit && !hasBOM {
		_, name, certain := charset.DetermineEncoding(raw, contentType)
		if !certain && utf8.Valid(raw) {
			return raw, nil
		}
		if certain && name == "utf-8" {
			return raw, nil
		}
	}
	r, err := charset.NewReader(bytes.NewReader(raw), contentType)
	if err != nil {
		return nil, err
	}
	decoded, err := io.ReadAll(io.LimitReader(sourceDocumentReader{ctx, r}, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(decoded)) > maxBytes {
		return nil, ErrInvalid
	}
	return decoded, nil
}

func isEPUBSkipTag(tag string) bool {
	switch tag {
	case "script", "style", "head", "svg", "template", "nav", "noscript":
		return true
	default:
		return false
	}
}

func isEPUBHeadingTag(tag string) bool {
	return tag == "h1" || tag == "h2" || tag == "h3"
}

func isEPUBBlockTag(tag string) bool {
	switch tag {
	case "p", "div", "section", "article", "h1", "h2", "h3", "h4", "br", "li", "blockquote", "tr":
		return true
	default:
		return false
	}
}

func extractEPUBText(ctx context.Context, raw []byte, maxOut int) (string, string, error) {
	if bytes.IndexByte(raw, 0) >= 0 {
		raw = bytes.ReplaceAll(raw, []byte{0}, nil)
	}
	if !utf8.Valid(raw) {
		raw = bytes.ToValidUTF8(raw, []byte("\uFFFD"))
	}
	z := html.NewTokenizer(bytes.NewReader(raw))
	var head string
	var out strings.Builder
	lastNewline := false
	writeByte := func(b byte) bool {
		if b == '\n' {
			if out.Len() == 0 || lastNewline {
				return true
			}
			lastNewline = true
		} else {
			lastNewline = false
		}
		if out.Len()+1 > maxOut {
			return false
		}
		out.WriteByte(b)
		return true
	}
	writeString := func(s string) bool {
		if s == "" {
			return true
		}
		if out.Len()+len(s) > maxOut {
			return false
		}
		out.WriteString(s)
		lastNewline = s[len(s)-1] == '\n'
		return true
	}
	var stack []string
	skipDepth, headingDepth, tokens := 0, 0, 0
	popOne := func() bool {
		closed := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if isEPUBSkipTag(closed) {
			skipDepth--
		}
		if isEPUBHeadingTag(closed) {
			headingDepth--
		}
		if skipDepth == 0 && isEPUBBlockTag(closed) && closed != "br" {
			return writeByte('\n')
		}
		return true
	}
	for {
		tokens++
		if tokens > maxEPUBTokens {
			return "", "", ErrInvalid
		}
		if tokens%256 == 0 {
			if err := ctx.Err(); err != nil {
				return "", "", err
			}
		}
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			if errors.Is(z.Err(), io.EOF) {
				var lines []string
				for line := range strings.SplitSeq(out.String(), "\n") {
					if trimmed := strings.TrimSpace(line); trimmed != "" {
						lines = append(lines, trimmed)
					}
				}
				return head, strings.Join(lines, "\n"), nil
			}
			return "", "", z.Err()
		case html.SelfClosingTagToken:
			z.NextIsNotRawText()
			name, _ := z.TagName()
			if skipDepth == 0 && isEPUBBlockTag(string(name)) {
				if !writeByte('\n') {
					return "", "", ErrInvalid
				}
			}
		case html.StartTagToken:
			name, _ := z.TagName()
			tag := string(name)
			if isHTMLVoidTag(tag) {
				if skipDepth == 0 && isEPUBBlockTag(tag) && !writeByte('\n') {
					return "", "", ErrInvalid
				}
				continue
			}
			if shouldAutoCloseTop(stack, tag) && !popOne() {
				return "", "", ErrInvalid
			}
			if len(stack) >= maxSourceTreeDepth {
				return "", "", ErrInvalid
			}
			if skipDepth == 0 && isEPUBBlockTag(tag) && !writeByte('\n') {
				return "", "", ErrInvalid
			}
			stack = append(stack, tag)
			if isEPUBSkipTag(tag) {
				skipDepth++
			}
			if isEPUBHeadingTag(tag) {
				headingDepth++
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			tag := string(name)
			if isHTMLVoidTag(tag) {
				continue
			}
			for i := len(stack) - 1; i >= 0; i-- {
				if stack[i] == tag {
					for len(stack) > i {
						if !popOne() {
							return "", "", ErrInvalid
						}
					}
					break
				}
			}
		case html.TextToken:
			if skipDepth != 0 {
				continue
			}
			rawText := string(z.Text())
			text := strings.Join(strings.Fields(rawText), " ")
			if text != "" {
				if (strings.HasPrefix(rawText, " ") || strings.HasPrefix(rawText, "\n")) && out.Len() > 0 && !writeByte(' ') {
					return "", "", ErrInvalid
				}
				if !writeString(text) {
					return "", "", ErrInvalid
				}
				if (strings.HasSuffix(rawText, " ") || strings.HasSuffix(rawText, "\n")) && !writeByte(' ') {
					return "", "", ErrInvalid
				}
				if headingDepth > 0 && head == "" {
					head = text
				}
			}
		}
	}
}

func parseEPUB(ctx context.Context, fallback string, data []byte) (Book, error) {
	if err := ctx.Err(); err != nil {
		return Book{}, err
	}
	fail := func() (Book, error) {
		if err := ctx.Err(); err != nil {
			return Book{}, err
		}
		return Book{}, fmt.Errorf("%w：未找到可读取的 EPUB 文字内容，暂不支持 DRM 或固定版式", ErrInvalid)
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) > maxArchiveEntries {
		return fail()
	}
	files := map[string]*zip.File{}
	for _, f := range z.File {
		name := path.Clean(f.Name)
		if name != "." && !strings.HasPrefix(name, "/") && !strings.HasPrefix(name, "../") && name != ".." {
			files[name] = f
		}
	}
	compressedRemaining := int64(len(data))
	read := func(name string, max int64) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f := files[name]
		if f == nil || max < 0 || f.UncompressedSize64 > uint64(max) || f.CompressedSize64 > uint64(compressedRemaining) {
			return nil, ErrInvalid
		}
		compressedRemaining -= int64(f.CompressedSize64)
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer r.Close()
		b, err := io.ReadAll(io.LimitReader(sourceDocumentReader{ctx, r}, max+1))
		if err != nil {
			return nil, err
		}
		if int64(len(b)) > max {
			return nil, ErrInvalid
		}
		return b, nil
	}
	var container struct {
		Roots []struct {
			File string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	raw, err := read("META-INF/container.xml", 128<<10)
	if err != nil || decodeXML(raw, &container) != nil || len(container.Roots) == 0 {
		return fail()
	}
	opf := path.Clean(container.Roots[0].File)
	var pkg struct {
		Title  string `xml:"metadata>title"`
		Author string `xml:"metadata>creator"`
		Items  []struct {
			ID   string `xml:"id,attr"`
			Href string `xml:"href,attr"`
		} `xml:"manifest>item"`
		Spine []struct {
			ID string `xml:"idref,attr"`
		} `xml:"spine>itemref"`
	}
	raw, err = read(opf, 1<<20)
	if err != nil || decodeXML(raw, &pkg) != nil || len(pkg.Spine) > maxChapters {
		return fail()
	}
	names := map[string]string{}
	for _, item := range pkg.Items {
		u, err := url.Parse(item.Href)
		if err != nil || u.IsAbs() || u.Host != "" || strings.HasPrefix(u.Path, "/") {
			continue
		}
		names[item.ID] = path.Join(path.Dir(opf), u.Path)
	}
	b := Book{
		Title:  label(sanitizeUTF8(pkg.Title), fallback, 120),
		Author: label(sanitizeUTF8(pkg.Author), "", 90),
		Format: "EPUB",
	}
	remaining := int64(maxBookText)
	seenSpine := make(map[string]bool, len(pkg.Spine))
	for _, ref := range pkg.Spine {
		if err := ctx.Err(); err != nil {
			return Book{}, err
		}
		name := names[ref.ID]
		if name == "" {
			return fail()
		}
		if seenSpine[name] {
			continue
		}
		seenSpine[name] = true
		chapterMax := min(remaining, 2<<20)
		raw, err := read(name, chapterMax)
		if err != nil {
			return fail()
		}
		decoded, err := decodeEPUBXHTML(ctx, raw, chapterMax)
		if err != nil {
			return fail()
		}
		remaining -= max(int64(len(raw)), int64(len(decoded)))
		title, text, err := extractEPUBText(ctx, decoded, int(chapterMax))
		if err != nil {
			return fail()
		}
		if text != "" {
			b.Chapters = append(b.Chapters, splitText(label(title, fmt.Sprintf("第 %d 节", len(b.Chapters)+1), 100), text)...)
		}
		if len(b.Chapters) > maxChapters {
			return fail()
		}
	}
	if len(b.Chapters) == 0 {
		return fail()
	}
	return b, nil
}

func htmlText(node *html.Node) (string, string) {
	var head string
	var out strings.Builder
	var walk func(*html.Node, bool)
	walk = func(n *html.Node, heading bool) {
		if n.Type == html.ElementNode && slices.Contains([]string{"script", "style", "head", "svg", "template", "nav", "noscript"}, n.Data) {
			return
		}
		isHeading := n.Type == html.ElementNode && slices.Contains([]string{"h1", "h2", "h3"}, n.Data)
		line := n.Type == html.ElementNode && slices.Contains([]string{"p", "div", "section", "article", "h1", "h2", "h3", "h4", "br", "li", "blockquote", "tr"}, n.Data)
		if line {
			out.WriteByte('\n')
		}
		if n.Type == html.TextNode {
			text := strings.Join(strings.Fields(n.Data), " ")
			if text != "" {
				if (strings.HasPrefix(n.Data, " ") || strings.HasPrefix(n.Data, "\n")) && out.Len() > 0 {
					out.WriteByte(' ')
				}
				out.WriteString(text)
				if strings.HasSuffix(n.Data, " ") || strings.HasSuffix(n.Data, "\n") {
					out.WriteByte(' ')
				}
				if heading && head == "" {
					head = text
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, heading || isHeading)
		}
		if line && n.Data != "br" {
			out.WriteByte('\n')
		}
	}
	walk(node, false)
	var lines []string
	for line := range strings.SplitSeq(out.String(), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return head, strings.Join(lines, "\n")
}
