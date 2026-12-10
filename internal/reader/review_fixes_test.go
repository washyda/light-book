package reader

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/text/encoding/simplifiedchinese"

	"light-book/internal/catalog"
	"light-book/internal/database"
)

func buildTestEPUB(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSplitTextHandlesInvalidUTF8AndFourByteRunes(t *testing.T) {
	invalid := strings.Repeat("\x80", maxChapterText+10)
	parts := splitText("测试", invalid)
	if len(parts) != 2 || len(parts[0].Text) != maxChapterText || len(parts[1].Text) != 10 {
		t.Fatalf("unexpected split of invalid bytes: count=%d", len(parts))
	}

	prefix := strings.Repeat("a", maxChapterText-1)
	valid := prefix + "𠜎tail"
	parts = splitText("四字节", valid)
	if len(parts) != 2 || !utf8.ValidString(parts[0].Text) || !utf8.ValidString(parts[1].Text) {
		t.Fatalf("split broke UTF-8 boundary: count=%d valid0=%v valid1=%v", len(parts), utf8.ValidString(parts[0].Text), utf8.ValidString(parts[1].Text))
	}
	if parts[0].Text+parts[1].Text != valid {
		t.Fatal("split lost bytes around 4-byte rune boundary")
	}
}

func TestParseFileContextAndEPUBHardening(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ParseFileContext(canceled, "a.txt", []byte("正文")); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled for txt, got %v", err)
	}

	gbkText, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("第一章 初雪\n雪落无声。"))
	if err != nil {
		t.Fatal(err)
	}
	txt, err := ParseFileContext(context.Background(), "snow.txt", gbkText)
	if err != nil || len(txt.Chapters) != 1 || txt.Chapters[0].Title != "第一章 初雪" || txt.Chapters[0].Text != "雪落无声。" {
		t.Fatalf("gb18030 txt = %+v, err = %v", txt, err)
	}
	oversizedGBK := bytes.Repeat([]byte{0xB0, 0xA1}, maxBookText/3+1)
	if _, err := parseTXT(context.Background(), "big", oversizedGBK); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected oversized GB18030 rejection, got %v", err)
	}

	// Declared UTF-8 with invalid byte and NUL, self-closing script, skip tags, and duplicate spine.
	dirtyEPUB := buildTestEPUB(t, map[string]string{
		"META-INF/container.xml": `<?xml version="1.0" encoding="utf-8"?><container><rootfiles><rootfile full-path="OEBPS/book.opf"/></rootfiles></container>`,
		"OEBPS/book.opf": `<package><metadata><title>灯火</title><creator>阿雨</creator></metadata>
			<manifest><item id="c1" href="c1.xhtml"/></manifest>
			<spine><itemref idref="c1"/><itemref idref="c1"/></spine></package>`,
		"OEBPS/c1.xhtml": "<?xml version=\"1.0\" encoding=\"utf-8\"?><html><body><nav><p>目录忽略</p></nav><svg><text>svg忽略</text></svg><script src=\"x.js\"/><h2>第一章</h2><p>你好\x00\xff世界&#0;</p><template><p>模板忽略</p></template></body></html>",
	})
	if _, err := ParseFileContext(canceled, "dirty.epub", dirtyEPUB); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled for epub, got %v", err)
	}
	book, err := ParseFileContext(context.Background(), "dirty.epub", dirtyEPUB)
	if err != nil || len(book.Chapters) != 1 {
		t.Fatalf("dirty epub = %+v, err = %v", book, err)
	}
	gotText := book.Chapters[0].Text
	if !utf8.ValidString(gotText) || strings.ContainsRune(gotText, 0) || !strings.Contains(gotText, "你好\uFFFD世界\uFFFD") ||
		strings.Contains(gotText, "忽略") || book.Chapters[0].Title != "第一章" {
		t.Fatalf("unexpected sanitized epub chapter: %+v", book.Chapters[0])
	}

	// Non-UTF-8 OPF and XHTML declared as GB18030.
	gbOPF, err := simplifiedchinese.GB18030.NewEncoder().String(`<?xml version="1.0" encoding="gb18030"?><package><metadata><title>山河卷</title><creator>青岚</creator></metadata><manifest><item id="c1" href="c1.xhtml"/></manifest><spine><itemref idref="c1"/></spine></package>`)
	if err != nil {
		t.Fatal(err)
	}
	gbChapter, err := simplifiedchinese.GB18030.NewEncoder().String(`<?xml version="1.0" encoding="gb18030"?><html><body><h1>序</h1><p>长风万里。</p></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	gbEPUB := buildTestEPUB(t, map[string]string{
		"META-INF/container.xml": `<container><rootfiles><rootfile full-path="book.opf"/></rootfiles></container>`,
		"book.opf":               gbOPF,
		"c1.xhtml":               gbChapter,
	})
	gbBook, err := ParseFile("gb.epub", gbEPUB)
	if err != nil || gbBook.Title != "山河卷" || gbBook.Author != "青岚" || len(gbBook.Chapters) != 1 || gbBook.Chapters[0].Text != "序\n长风万里。" {
		t.Fatalf("gb18030 epub = %+v, err = %v", gbBook, err)
	}

	// Deep active formatting elements rejected cleanly without DOM recursion.
	var afe strings.Builder
	for i := range maxSourceTreeDepth + 16 {
		fmt.Fprintf(&afe, `<b a="%d">`, i)
	}
	afe.WriteString("boom")
	afeEPUB := buildTestEPUB(t, map[string]string{
		"META-INF/container.xml": `<container><rootfiles><rootfile full-path="book.opf"/></rootfiles></container>`,
		"book.opf":               `<package><manifest><item id="c1" href="c1.xhtml"/></manifest><spine><itemref idref="c1"/></spine></package>`,
		"c1.xhtml":               afe.String(),
	})
	if _, err := ParseFile("afe.epub", afeEPUB); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected deep EPUB markup rejection, got %v", err)
	}

	// Overlapping central directory entries exceeding archive compressed budget.
	payload := strings.Repeat("<p>压缩重叠内容用于测试配额限制。</p>", 400)
	twoEPUB := buildOverlappingEPUB(t, payload)
	if _, err := ParseFile("overlap.epub", twoEPUB); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected overlapping ZIP EPUB rejection, got %v", err)
	}
}

func buildOverlappingEPUB(t *testing.T, payload string) []byte {
	t.Helper()
	var manifest, spine strings.Builder
	const copies = 20
	for i := range copies {
		fmt.Fprintf(&manifest, `<item id="c%d" href="c%d.xhtml"/>`, i, i)
		fmt.Fprintf(&spine, `<itemref idref="c%d"/>`, i)
	}
	opf := `<package><manifest>` + manifest.String() + `</manifest><spine>` + spine.String() + `</spine></package>`
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	writeEntry := func(name, body string) {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Fatal(err)
		}
	}
	writeEntry("META-INF/container.xml", `<container><rootfiles><rootfile full-path="book.opf"/></rootfiles></container>`)
	writeEntry("book.opf", opf)
	writeEntry("c0.xhtml", "<html><body>"+payload+"</body></html>")
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	eocdOff := bytes.LastIndex(raw, []byte{0x50, 0x4b, 0x05, 0x06})
	cdSize := binary.LittleEndian.Uint32(raw[eocdOff+12 : eocdOff+16])
	cdOff := binary.LittleEndian.Uint32(raw[eocdOff+16 : eocdOff+20])
	cd := raw[cdOff : cdOff+cdSize]
	c0Pos := bytes.Index(cd, []byte("c0.xhtml"))
	recStart := bytes.LastIndex(cd[:c0Pos], []byte{0x50, 0x4b, 0x01, 0x02})
	c0Rec := append([]byte(nil), cd[recStart:]...)
	var out bytes.Buffer
	out.Write(raw[:cdOff])
	out.Write(cd)
	for i := 1; i < copies; i++ {
		name := fmt.Sprintf("c%d.xhtml", i)
		rec := make([]byte, 0, len(c0Rec)-len("c0.xhtml")+len(name))
		rec = append(rec, c0Rec[:46]...)
		binary.LittleEndian.PutUint16(rec[28:30], uint16(len(name)))
		rec = append(rec, name...)
		rec = append(rec, c0Rec[46+len("c0.xhtml"):]...)
		out.Write(rec)
	}
	newCDSize := uint32(out.Len()) - cdOff
	eocd := append([]byte(nil), raw[eocdOff:]...)
	total := uint16(3 + copies - 1)
	binary.LittleEndian.PutUint16(eocd[8:10], total)
	binary.LittleEndian.PutUint16(eocd[10:12], total)
	binary.LittleEndian.PutUint32(eocd[12:16], newCDSize)
	out.Write(eocd)
	return out.Bytes()
}

func TestSourceHTMLTokenLimitsAndGzipAndBodyClose(t *testing.T) {
	ctx := context.Background()
	var afe strings.Builder
	for i := range maxSourceFormattingDepth + 5 {
		fmt.Fprintf(&afe, `<b a="%d">`, i)
	}
	if withinSourceHTMLTokenLimits(ctx, []byte(afe.String())) {
		t.Fatal("expected deep active formatting elements to be rejected")
	}

	var catalogHTML strings.Builder
	catalogHTML.WriteString("<ul>")
	for i := range 2500 {
		fmt.Fprintf(&catalogHTML, `<li><a href="/c/%d">第%d章</a></li>`, i, i)
	}
	catalogHTML.WriteString("</ul>")
	if !withinSourceHTMLTokenLimits(ctx, []byte(catalogHTML.String())) {
		t.Fatal("valid 2500-link catalog rejected by HTML token precheck")
	}

	var tableHTML strings.Builder
	tableHTML.WriteString("<table>")
	for range 60 {
		tableHTML.WriteString("<tr><td><b>row</td></tr>")
	}
	tableHTML.WriteString("</table>")
	if !withinSourceHTMLTokenLimits(ctx, []byte(tableHTML.String())) {
		t.Fatal("table rows with cell-scoped formatting rejected")
	}

	e := NewEngine(nil)
	transport, ok := e.client.Transport.(*http.Transport)
	if !ok || !transport.DisableCompression {
		t.Fatal("expected source transport to set DisableCompression: true")
	}

	gzipBytes := func(raw []byte) []byte {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		if _, err := gz.Write(raw); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}

	var bodyClosed atomic.Bool
	goodGZ := gzipBytes([]byte("<p>压缩正文</p>"))
	bombGZ := gzipBytes(bytes.Repeat([]byte("a"), maxSourceResponseBytes+1024))
	e.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Accept-Encoding") != "gzip" {
			t.Fatalf("missing Accept-Encoding: gzip, got %q", req.Header.Get("Accept-Encoding"))
		}
		switch req.URL.Path {
		case "/ok":
			body := &trackingReadCloser{Reader: bytes.NewReader(goodGZ), onClose: func() { bodyClosed.Store(true) }}
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html; charset=utf-8"}, "Content-Encoding": {"gzip"}}, Body: body, Request: req}, nil
		case "/bomb":
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html; charset=utf-8"}, "Content-Encoding": {"gzip"}}, Body: io.NopCloser(bytes.NewReader(bombGZ)), Request: req}, nil
		case "/br":
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html; charset=utf-8"}, "Content-Encoding": {"br"}}, Body: io.NopCloser(strings.NewReader("raw")), Request: req}, nil
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
			return nil, nil
		}
	})

	// Hold all parser slots until bodyClosed flips true to verify resp.Body closes before parser wait.
	for range cap(e.parser) {
		e.parser <- struct{}{}
	}
	go func() {
		deadline := time.Now().Add(2 * time.Second)
		for !bodyClosed.Load() && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		for range cap(e.parser) {
			<-e.parser
		}
	}()
	doc, _, err := e.document(ctx, sourceURLForTest(t, "https://books.example/ok"))
	if err != nil || !bodyClosed.Load() || strings.TrimSpace(doc.Text()) != "压缩正文" {
		t.Fatalf("gzip document failed: err=%v closed=%v", err, bodyClosed.Load())
	}
	if _, _, err := e.document(ctx, sourceURLForTest(t, "https://books.example/bomb")); !errors.Is(err, ErrFetch) {
		t.Fatalf("gzip bomb was not rejected: %v", err)
	}
	if _, _, err := e.document(ctx, sourceURLForTest(t, "https://books.example/br")); !errors.Is(err, ErrFetch) {
		t.Fatalf("unsupported brotli encoding was not rejected: %v", err)
	}
}

type trackingReadCloser struct {
	io.Reader
	onClose func()
	once    sync.Once
}

func (t *trackingReadCloser) Close() error {
	t.once.Do(t.onClose)
	return nil
}

func TestCompatibleRejectsUnsupportedOptionalNavigationRules(t *testing.T) {
	base := map[string]any{
		"bookSourceName": "测试",
		"bookSourceUrl":  "https://books.example",
		"searchUrl":      "/search?q={{key}}",
		"ruleSearch":     map[string]string{"bookList": ".r", "name": "a@text", "bookUrl": "a@href"},
		"ruleToc":        map[string]string{"chapterList": "#t a", "chapterName": "text", "chapterUrl": "href"},
		"ruleContent":    map[string]string{"content": "#c@html"},
	}
	src := catalog.Source{URL: "https://books.example", Enabled: true}
	for _, mutate := range []func(map[string]any){
		func(m map[string]any) { m["ruleBookInfo"] = map[string]string{"tocUrl": "@js:next()"} },
		func(m map[string]any) { m["ruleToc"].(map[string]string)["nextTocUrl"] = "//a/@href" },
		func(m map[string]any) { m["ruleContent"].(map[string]string)["nextContentUrl"] = "$.next" },
	} {
		rawBase, _ := json.Marshal(base)
		var copyMap map[string]any
		_ = json.Unmarshal(rawBase, &copyMap)
		copyToc := map[string]string{}
		for k, v := range copyMap["ruleToc"].(map[string]any) {
			copyToc[k] = v.(string)
		}
		copyMap["ruleToc"] = copyToc
		copyContent := map[string]string{}
		for k, v := range copyMap["ruleContent"].(map[string]any) {
			copyContent[k] = v.(string)
		}
		copyMap["ruleContent"] = copyContent
		mutate(copyMap)
		raw, _ := json.Marshal(copyMap)
		if _, ok := compatible(src, raw); ok {
			t.Fatalf("accepted unsupported navigation rule: %s", raw)
		}
	}
}

func TestSchedulerOrderingSearchCoverAndProbe(t *testing.T) {
	// Engine.Search applies a default deadline and acquires domain slot before job slot.
	e := newSearchTestEngine(t)
	src := addSearchSource(t, e.catalog, "单源", "single.example", true)
	e.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		if _, hasDeadline := req.Context().Deadline(); !hasDeadline {
			t.Fatal("Engine.Search did not attach a default deadline")
		}
		if req.Context().Value(heldSourceDomainKey{}) != "single.example" {
			t.Fatalf("Engine.Search did not hold domain slot before request: %v", req.Context().Value(heldSourceDomainKey{}))
		}
		return searchHTML(200, searchRow("/b", "书", "作者", ""), req), nil
	})
	if items, err := e.Search(context.Background(), "u1", src.ID, "书"); err != nil || len(items) != 1 {
		t.Fatalf("Search = %+v, %v", items, err)
	}

	// ProbeSource carries backgroundSourceKey{}, checks background budget, and releases slots between calls.
	pe, target := probeFixture(t)
	for range cap(pe.background) {
		pe.background <- struct{}{}
	}
	if o := pe.ProbeSource(context.Background(), target); o.Outcome != "" {
		t.Fatalf("ProbeSource did not bail out when background slots were full: %+v", o)
	}
	for range cap(pe.background) {
		<-pe.background
	}
	pe.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		if req.Context().Value(backgroundSourceKey{}) != true {
			t.Fatal("ProbeSource dropped backgroundSourceKey{}")
		}
		if len(pe.slots) != 1 || len(pe.background) != 1 {
			t.Fatalf("expected single per-request probe job slot, slots=%d bg=%d", len(pe.slots), len(pe.background))
		}
		return searchHTML(200, "", req), nil
	})
	_ = pe.ProbeSource(context.Background(), target)
	if len(pe.slots) != 0 || len(pe.background) != 0 {
		t.Fatalf("ProbeSource leaked slots: slots=%d bg=%d", len(pe.slots), len(pe.background))
	}
	for range cap(pe.background) {
		pe.background <- struct{}{}
	}
	probeCtx := context.WithValue(backgroundSourceContext(context.Background()), sourceProbeKey{}, true)
	if _, _, err := pe.document(probeCtx, sourceURLForTest(t, "https://books.example/search?q=x")); !errors.Is(err, ErrNetworkBusy) {
		t.Fatalf("expected ErrNetworkBusy from probing document when background saturated, got %v", err)
	}
	for range cap(pe.background) {
		<-pe.background
	}

	// ShelfCover releases origin domain slot before requesting cross-site CDN cover and scopes negative cache by sourceID.
	store, ce, user, _ := sourceSwitchFixture(t)
	s1 := addSearchSource(t, ce.catalog, "源一", "books.example", true)
	s2 := addSearchSource(t, ce.catalog, "源二", "m.books.example", true)
	b1, _, err := store.saveOnlineBook(context.Background(), user.Username, Book{Title: "一", Format: "在线", SourceID: s1.ID, Chapters: []Chapter{{Title: "第一章"}}}, []bookLocation{{s1.ID, "https://books.example/detail"}})
	if err != nil {
		t.Fatal(err)
	}
	b2, _, err := store.saveOnlineBook(context.Background(), user.Username, Book{Title: "二", Format: "在线", SourceID: s2.ID, Chapters: []Chapter{{Title: "第一章"}}}, []bookLocation{{s2.ID, "https://books.example/detail"}})
	if err != nil {
		t.Fatal(err)
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewNRGBA(image.Rect(0, 0, 40, 60))); err != nil {
		t.Fatal(err)
	}
	detailHits := 0
	ce.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Hostname() {
		case "books.example":
			detailHits++
			if detailHits == 1 {
				return searchHTML(200, `<main>no cover</main>`, req), nil
			}
			return searchHTML(200, `<meta property="og:image" content="https://cdn.example/c.png">`, req), nil
		case "cdn.example":
			ce.domains.mu.Lock()
			originState := ce.domains.byKey["books.example"]
			ce.domains.mu.Unlock()
			if originState != nil && originState.active != 0 {
				t.Fatalf("origin domain slot still held during CDN fetch: active=%d", originState.active)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(pngBuf.Bytes())), Request: req}, nil
		default:
			t.Fatalf("unexpected host %s", req.URL)
			return nil, nil
		}
	})
	if _, err := ce.ShelfCover(context.Background(), store, user.Username, b1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for b1 missing cover, got %v", err)
	}
	if _, err := ce.ShelfCover(context.Background(), store, user.Username, b2.ID); err != nil {
		t.Fatalf("negative cover cache leaked across sourceIDs: %v", err)
	}
}

func TestLegadoRulesReplaceLengthLimitsAndCache(t *testing.T) {
	re := regexp.MustCompile(`(?P<w>[a-z]+)-([0-9]+)(?P<opt>Z)?(?P<w>!)`)
	src := "abc-42!"
	m := re.FindStringSubmatchIndex(src)
	for _, tpl := range []string{"$0", "$1", "$01", "${1}", "${2}", "$3", "$w", "${w}", "$$", "$$1", "$", "${}", "${bad!}", "$99", "pre-$opt-post"} {
		want := len(re.ExpandString(nil, tpl, src, m))
		if got := expandedReplaceLen(re, tpl, m); got != want {
			t.Errorf("expandedReplaceLen(%q) = %d, want %d", tpl, got, want)
		}
	}

	big := strings.Repeat("a", maxChapterText)
	if got := applyReplace(big, ".+##$0$0$0"); got != big {
		t.Fatal("applyReplace did not reject oversized expansion")
	}
	nearLimit := strings.Repeat("b", maxChapterText*2)
	if got := applyReplace(nearLimit, "^b##bb"); got != nearLimit {
		t.Fatal("applyReplace did not reject oversized trailing append")
	}

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(`<div><p class="a">ok</p></div>`))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tooManySegments := strings.Repeat("div@", maxRuleSegments) + "p"
	if got := selectRule(ctx, doc.Selection, tooManySegments); got.Length() != 0 {
		t.Fatal("selectRule exceeded maxRuleSegments")
	}
	tooManyBranches := strings.Repeat(".a||", maxRuleBranches) + ".a"
	if got := valueRule(ctx, doc.Selection, tooManyBranches, false); got != "" {
		t.Fatal("valueRule exceeded maxRuleBranches")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if got := valueRule(canceled, doc.Selection, ".a@text", false); got != "" {
		t.Fatalf("valueRule ignored canceled context: %q", got)
	}

	cache := boundedCache[int]{limit: 2}
	cache.put("a", 1)
	cache.put("b", 2)
	cache.put("c", 3)
	if _, ok := cache.get("a"); ok {
		t.Fatal("boundedCache did not evict oldest entry")
	}
	if v, ok := cache.get("c"); !ok || v != 3 {
		t.Fatalf("boundedCache missing inserted entry: %d %v", v, ok)
	}
}

func TestTicketLimitAndCoverDrop(t *testing.T) {
	e := NewEngine(nil)
	longURL, _ := url.Parse("https://books.example/" + strings.Repeat("x", 4060))
	longCover := "https://cdn.example/" + strings.Repeat("c", maxCoverURL-len("https://cdn.example/"))
	hit := searchHit{
		title:   strings.Repeat("书", 120),
		author:  strings.Repeat("作", 90),
		cover:   longCover,
		address: longURL,
	}
	res := e.signSearchHit(strings.Repeat("u", 32), strings.Repeat("s", 64), hit, time.Now().Add(time.Minute).Unix())
	if len(res.Ticket) <= 8192 || len(res.Ticket) > maxTicketBytes {
		t.Fatalf("unexpected ticket length %d (want 8192 < len <= %d)", len(res.Ticket), maxTicketBytes)
	}
	if _, err := e.openTicket(strings.Repeat("u", 32), res.Ticket); err != nil {
		t.Fatalf("valid long ticket rejected: %v", err)
	}
	if _, err := e.openTicket("u", strings.Repeat("a", maxTicketBytes)+".b"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized ticket accepted: %v", err)
	}
	// When an extra-long UID pushes the signed ticket past maxTicketBytes, Cover is dropped to fit.
	hugeUID := strings.Repeat("u", 1600)
	trimmed := e.signSearchHit(hugeUID, "s", hit, time.Now().Add(time.Minute).Unix())
	if len(trimmed.Ticket) > maxTicketBytes {
		t.Fatalf("ticket still exceeded maxTicketBytes after dropping cover: %d", len(trimmed.Ticket))
	}
	opened, err := e.openTicket(hugeUID, trimmed.Ticket)
	if err != nil || opened.Cover != "" {
		t.Fatalf("expected cover stripped from near-limit ticket: %+v, %v", opened, err)
	}
}

func TestNormalizeAuthorSuffixAndConcurrency(t *testing.T) {
	for input, want := range map[string]string{
		"吴承恩 著":     "吴承恩",
		"作者：吴承恩 著":  "吴承恩",
		"吴 承 恩 著":   "吴承恩",
		"Rowling 著": "rowling",
		"某某著":       "某某著",
		"著":         "著",
	} {
		if got := normalizeAuthor(input); got != want {
			t.Errorf("normalizeAuthor(%q) = %q, want %q", input, got, want)
		}
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 100 {
				if !SameBook("《西游记》", "作者：吴承恩 著", "西游记", "吴承恩") {
					t.Error("SameBook returned false concurrently")
				}
			}
		})
	}
	wg.Wait()
}

func TestStoreReadDBContextMethodsAndActiveSourceProtection(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "reader.db")
	writeDB, err := database.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writeDB.Close() })
	readDB, err := database.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = readDB.Close() })

	store, err := Open(writeDB)
	if err != nil {
		t.Fatal(err)
	}
	store.SetReadDB(readDB)

	// Index reader_book_sources_lookup exists.
	var idxCount int
	if err := writeDB.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name = 'reader_book_sources_lookup'`).Scan(&idxCount); err != nil || idxCount != 1 {
		t.Fatalf("missing reader_book_sources_lookup index: count=%d err=%v", idxCount, err)
	}

	acct, err := store.CreateAccountContext(ctx, "ReaderOne", "Reader", "valid-password")
	if err != nil || acct.Username != "readerone" {
		t.Fatalf("CreateAccountContext = %+v, %v", acct, err)
	}
	enabled := true
	updated, err := store.UpdateAccountContext(ctx, "  READERONE ", &enabled, "new-valid-password")
	if err != nil || updated.Username != "readerone" {
		t.Fatalf("UpdateAccountContext did not normalize username: %+v, %v", updated, err)
	}
	_, token, _, err := store.LoginReplacing(ctx, "readerone", "new-valid-password", "")
	if err != nil {
		t.Fatal(err)
	}
	book, _, err := store.saveOnlineBook(ctx, acct.Username, Book{
		Title: "归途", Author: "林岚", Format: "在线", SourceID: "src-a",
		Chapters: []Chapter{{Title: "第一章", URL: "https://a.example/1"}},
	}, []bookLocation{{"src-a", "https://a.example/orig"}, {"src-b", "https://b.example/old"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.saveBookLocations(ctx, acct.Username, book.ID, []bookLocation{{"src-a", "https://a.example/hijack"}, {"src-b", "https://b.example/new"}}); err != nil {
		t.Fatal(err)
	}
	_, locs, err := store.bookLocations(ctx, acct.Username, book.ID)
	if err != nil || !slices.Equal(locs, []bookLocation{{"src-a", "https://a.example/orig"}, {"src-b", "https://b.example/new"}}) {
		t.Fatalf("saveBookLocations overwrote active source URL: %+v, %v", locs, err)
	}
	saved, err := store.SaveProgressContext(ctx, acct.Username, book.ID, Progress{Chapter: 0, Position: 0.5})
	if err != nil || saved.Progress.Position != 0.5 {
		t.Fatalf("SaveProgressContext = %+v, %v", saved, err)
	}
	if _, err := store.Authenticate(ctx, token); err != nil {
		t.Fatalf("Authenticate via readDB failed: %v", err)
	}
	if list, err := store.ListAccounts(ctx); err != nil || len(list) != 1 {
		t.Fatalf("ListAccounts via readDB = %+v, %v", list, err)
	}
	if shelf, err := store.ListShelf(ctx, acct.Username); err != nil || len(shelf) != 1 {
		t.Fatalf("ListShelf via readDB = %+v, %v", shelf, err)
	}

	// Closing readDB proves pure reads routed through readDB; clearing with nil falls back to writeDB.
	_ = readDB.Close()
	if _, err := store.ListShelf(ctx, acct.Username); err == nil {
		t.Fatal("expected ListShelf to fail when dedicated readDB is closed")
	}
	store.SetReadDB(nil)
	if shelf, err := store.ListShelf(ctx, acct.Username); err != nil || len(shelf) != 1 {
		t.Fatalf("fallback to primary DB failed: %+v, %v", shelf, err)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := store.CreateAccountContext(canceled, "other", "", "valid-password"); !errors.Is(err, context.Canceled) {
		t.Fatalf("CreateAccountContext ignored cancel: %v", err)
	}
	if _, err := store.UpdateAccountContext(canceled, "readerone", &enabled, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("UpdateAccountContext ignored cancel: %v", err)
	}
	if _, err := store.SaveProgressContext(canceled, acct.Username, book.ID, Progress{Chapter: 0, Position: 0.6}); !errors.Is(err, context.Canceled) {
		t.Fatalf("SaveProgressContext ignored cancel: %v", err)
	}
	if err := store.RemoveBookContext(canceled, acct.Username, book.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("RemoveBookContext ignored cancel: %v", err)
	}
	if err := store.RemoveBookContext(ctx, acct.Username, book.ID); err != nil {
		t.Fatalf("RemoveBookContext failed: %v", err)
	}
}

func TestStreamBookSourcesPreservesInFlightWhenBudgetExhausted(t *testing.T) {
	store, engine, user, _ := sourceSwitchFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	origin := addSearchSource(t, engine.catalog, "主源", "origin.example", true)
	locs := []bookLocation{{origin.ID, origin.URL + "/book"}}
	var target catalog.Source
	for i := range MaxOnlineAlternatives {
		s := addSearchSource(t, engine.catalog, fmt.Sprintf("备选%02d", i), fmt.Sprintf("alt-%02d.example", i), true)
		if i == 0 {
			target = s
		}
		locs = append(locs, bookLocation{s.ID, s.URL + "/old"})
	}
	book, _, err := store.saveOnlineBook(ctx, user.Username, Book{Title: "听潮", Author: "青松", Format: "在线", SourceID: origin.ID, Chapters: []Chapter{{Title: "第一章"}}}, locs)
	if err != nil {
		t.Fatal(err)
	}
	releaseTarget := make(chan struct{})
	targetStarted := make(chan struct{})
	searchReturned := make(chan struct{})
	var searchOnce, targetOnce sync.Once
	engine.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/search" {
			if req.URL.Hostname() == "alt-00.example" {
				<-targetStarted
				defer searchOnce.Do(func() { close(searchReturned) })
				return searchHTML(200, searchRow("/new", "听潮", "青松", ""), req), nil
			}
			return searchHTML(200, "", req), nil
		}
		if req.URL.Hostname() == "alt-00.example" {
			targetOnce.Do(func() { close(targetStarted) })
			<-releaseTarget
		}
		return searchHTML(200, `<nav id="chapters"><a href="/1">第一章</a></nav>`, req), nil
	})
	go func() {
		<-searchReturned
		time.Sleep(30 * time.Millisecond)
		close(releaseTarget)
	}()
	sawTarget := false
	err = engine.StreamBookSources(ctx, store, user.Username, user.ID, book.ID, true, func(update BookSourceUpdate) error {
		for _, chk := range update.Checks {
			if chk.SourceID == target.ID && chk.State == "ready" {
				sawTarget = true
			}
		}
		return nil
	})
	if err != nil || !sawTarget {
		t.Fatalf("in-flight check dropped when probeBudget == 0: sawTarget=%v err=%v", sawTarget, err)
	}
}

func TestSourceGoneReasonChineseOrdinalAndDuplicateCNAME(t *testing.T) {
	e := NewEngine(nil)
	var requestedHome *url.URL
	e.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		requestedHome = req.URL
		return searchHTML(410, "", req), nil
	})
	origin := sourceURLForTest(t, "https://books.example?from=legacy")
	emptySearch := sourceURLForTest(t, "https://books.example?q=test")
	goneErr := &sourceHTTPError{status: http.StatusGone, host: "books.example"}
	if reason := e.sourceGoneReason(context.Background(), goneErr, origin, emptySearch); reason != "" || requestedHome != nil {
		t.Fatalf("empty search path should match root home path: reason=%q url=%v", reason, requestedHome)
	}
	subSearch := sourceURLForTest(t, "https://books.example/search?q=test")
	if reason := e.sourceGoneReason(context.Background(), goneErr, origin, subSearch); reason == "" || requestedHome == nil || requestedHome.RawQuery != "" || requestedHome.ForceQuery {
		t.Fatalf("expected stripped home query in 410 corroboration: reason=%q url=%v", reason, requestedHome)
	}

	for input, want := range map[string]int{
		"十":     10,
		"十二":    12,
		"二十":    20,
		"一百零二":  102,
		"一千零二十": 1020,
		"两百零八":  208,
		"一二十":   0,
		"一零十":   0,
		"一百零零二": 0,
		"一百一二":  0,
		"一百零":   0,
		"零十":    0,
	} {
		if got := chineseOrdinal(input); got != want {
			t.Errorf("chineseOrdinal(%q) = %d, want %d", input, got, want)
		}
	}

	host := dnsmessage.MustNewName("books.example.")
	answers := []dnsmessage.Resource{
		{Header: dnsmessage.ResourceHeader{Name: host, Class: dnsmessage.ClassINET, TTL: 60}, Body: &dnsmessage.CNAMEResource{CNAME: dnsmessage.MustNewName("a.example.")}},
		{Header: dnsmessage.ResourceHeader{Name: host, Class: dnsmessage.ClassINET, TTL: 60}, Body: &dnsmessage.CNAMEResource{CNAME: dnsmessage.MustNewName("b.example.")}},
	}
	if _, _, err := dnsAnswerAddresses(answers, host.String(), dnsmessage.TypeA); !errors.Is(err, ErrFetch) {
		t.Fatalf("expected ErrFetch for multiple CNAMEs, got %v", err)
	}
}

func TestLegadoRulesReplaceFirstPrecedenceAndOwnText(t *testing.T) {
	ctx := context.Background()
	if got := applyReplace("foo bar foo", "##foo###"); got != " bar foo" {
		t.Fatalf("single delete got %q, want %q", got, " bar foo")
	}
	if got := applyReplace("foo bar foo", "##foo##baz###"); got != "baz bar foo" {
		t.Fatalf("single replace got %q, want %q", got, "baz bar foo")
	}
	if got := applyReplace("/book/index.html", "/index\\.html###"); got != "/book" {
		t.Fatalf("href single trim got %q, want %q", got, "/book")
	}
	if got := applyReplace("a-b-c", "##-## "); got != "a b c" {
		t.Fatalf("space replacement trimmed: got %q, want %q", got, "a b c")
	}

	markup := `<div><h1>书名<span>作者：某人</span></h1><p class="a">主值</p><p class="b">备1</p><p class="c">备2</p></div>`
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(markup))
	if err != nil {
		t.Fatal(err)
	}
	if got := valueRule(ctx, doc.Selection, "h1@ownText", false); got != "书名" {
		t.Fatalf("ownText included child element: got %q, want %q", got, "书名")
	}
	if got := valueRule(ctx, doc.Selection, ".a@text || .b@text && .c@text", false); got != "主值" {
		t.Fatalf("|| should bind looser than && when left matches: got %q", got)
	}
	if got := valueRule(ctx, doc.Selection, ".missing@text || .b@text && .c@text", false); got != "备1\n备2" {
		t.Fatalf("|| fallback should join && branch: got %q", got)
	}
	branchDoc, err := goquery.NewDocumentFromReader(strings.NewReader(`<div><span class="info">作者：林岚</span><span class="author">备用作者</span><span class="t1">状态：连载</span><span class="t2">玄幻</span></div>`))
	if err != nil {
		t.Fatal(err)
	}
	if got := valueRule(ctx, branchDoc.Selection, ".info@text##作者[:：]\\s* || .author@text", false); got != "林岚" {
		t.Fatalf("left branch regex before || failed: got %q, want %q", got, "林岚")
	}
	if got := valueRule(ctx, branchDoc.Selection, ".empty@text##作者[:：]\\s* || .author@text", false); got != "备用作者" {
		t.Fatalf("fallback after left branch regex failed: got %q, want %q", got, "备用作者")
	}
	if got := valueRule(ctx, branchDoc.Selection, ".t1@text##^状态： && .t2@text", false); got != "连载\n玄幻" {
		t.Fatalf("left branch regex before && failed: got %q, want %q", got, "连载\n玄幻")
	}
}

func TestRefreshBookCatalogUpdatesOnlyWhenChanged(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	engine := newSearchTestEngine(t)
	chaptersHTML := `<a href="/c/1">第一章</a><a href="/c/2">第二章</a>`
	engine.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		body := `<div id="chapters">` + chaptersHTML + `</div>`
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html; charset=utf-8"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})
	src := addSearchSource(t, engine.catalog, "连载源", "serial.example", true)
	acct, err := store.CreateAccount("serialreader", "Serial", "valid-password")
	if err != nil {
		t.Fatal(err)
	}
	saved, _, err := store.saveOnlineBook(ctx, acct.Username, Book{
		Title: "连载记", Author: "作者甲", Format: "在线", SourceID: src.ID,
		Chapters: []Chapter{
			{Title: "第一章", URL: "https://serial.example/c/1"},
			{Title: "第二章", URL: "https://serial.example/c/2"},
		},
	}, []bookLocation{{sourceID: src.ID, address: "https://serial.example/book/1"}})
	if err != nil {
		t.Fatal(err)
	}

	rev := saved.SourceRevision
	unchangedPos := Progress{Chapter: 1, Position: 0.25}
	unchanged, err := engine.RefreshBookCatalog(ctx, store, acct.Username, saved.ID, &rev, &unchangedPos)
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.Changed || unchanged.SourceRevision != saved.SourceRevision || unchanged.Chapters != 2 || unchanged.Progress != unchangedPos || unchanged.ReadAt == nil {
		t.Fatalf("expected unchanged refresh to preserve revision and persist progress: %+v", unchanged)
	}
	reloaded, _, err := store.GetBookDetails(ctx, acct.Username, saved.ID)
	if err != nil || reloaded.Progress != unchangedPos || reloaded.SourceRevision != saved.SourceRevision {
		t.Fatalf("reloaded book did not keep persisted progress: %+v, %v", reloaded, err)
	}

	chaptersHTML += `<a href="/c/3">第三章</a>`
	pos := Progress{Chapter: 1, Position: 0.4}
	updated, err := engine.RefreshBookCatalog(ctx, store, acct.Username, saved.ID, &rev, &pos)
	if err != nil {
		t.Fatal(err)
	}
	if !updated.Changed || updated.Added != 1 || updated.Chapters != 3 || updated.SourceRevision != saved.SourceRevision+1 || updated.Progress.Chapter != 1 {
		t.Fatalf("unexpected updated refresh result: %+v", updated)
	}
}
