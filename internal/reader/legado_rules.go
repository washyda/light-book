package reader

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"
	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"
)

const (
	maxRuleSegments = 32
	maxRuleBranches = 32
	maxRuleCache    = 512
)

type boundedCache[V any] struct {
	mu    sync.RWMutex
	limit int
	items map[string]V
	ring  []string
	next  int
}

func (c *boundedCache[V]) get(key string) (V, bool) {
	c.mu.RLock()
	v, ok := c.items[key]
	c.mu.RUnlock()
	return v, ok
}

func (c *boundedCache[V]) put(key string, value V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items = make(map[string]V, c.limit)
		c.ring = make([]string, 0, c.limit)
	}
	if _, exists := c.items[key]; exists {
		return
	}
	if len(c.ring) < c.limit {
		c.ring = append(c.ring, key)
	} else {
		delete(c.items, c.ring[c.next])
		c.ring[c.next] = key
		c.next = (c.next + 1) % c.limit
	}
	c.items[key] = value
}

var (
	selectorCache = boundedCache[cascadia.Selector]{limit: maxRuleCache}
	regexpCache   = boundedCache[*regexp.Regexp]{limit: maxRuleCache}
)

func compileSelector(segment string) (cascadia.Selector, error) {
	if sel, ok := selectorCache.get(segment); ok {
		return sel, nil
	}
	sel, err := cascadia.Compile(segment)
	if err != nil {
		return nil, err
	}
	selectorCache.put(segment, sel)
	return sel, nil
}

func compileRegexp(expr string) (*regexp.Regexp, error) {
	if r, ok := regexpCache.get(expr); ok {
		return r, nil
	}
	r, err := regexp.Compile(expr)
	if err != nil {
		return nil, err
	}
	regexpCache.put(expr, r)
	return r, nil
}

type rules struct {
	SearchURL  string `json:"searchUrl"`
	SourceType int    `json:"bookSourceType"`
	Search     struct {
		List         string `json:"bookList"`
		Name         string `json:"name"`
		Author       string `json:"author"`
		URL          string `json:"bookUrl"`
		Intro        string `json:"intro"`
		Cover        string `json:"coverUrl"`
		CheckKeyword string `json:"checkKeyWord"`
	} `json:"ruleSearch"`
	Info struct {
		Toc   string `json:"tocUrl"`
		Cover string `json:"coverUrl"`
	} `json:"ruleBookInfo"`
	Toc struct {
		List string `json:"chapterList"`
		Name string `json:"chapterName"`
		URL  string `json:"chapterUrl"`
		Next string `json:"nextTocUrl"`
	} `json:"ruleToc"`
	Content struct {
		Text    string `json:"content"`
		Replace string `json:"replaceRegex"`
		Next    string `json:"nextContentUrl"`
	} `json:"ruleContent"`
}

var unsupported = regexp.MustCompile("(?i)<js>|@js:|@json:|@xpath:|\\$\\.|\\{\\{|^//|\\[\\*\\]|\\$\\{|,\\s*\\{")
var positionSelector = regexp.MustCompile("^(.+?)\\.(-?[0-9]+)$")
var excludeSelector = regexp.MustCompile("^(.+?)!(-?[0-9]+(?::-?[0-9]+)*)$")
var attribute = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_:-]*$")

func selectRule(ctx context.Context, s *goquery.Selection, rule string) *goquery.Selection {
	rule = strings.TrimSpace(rule)
	if ctx.Err() != nil || rule == "" || len(rule) > 4096 || unsupported.MatchString(rule) {
		return s.Slice(0, 0)
	}
	if strings.HasPrefix(strings.ToLower(rule), "@css:") {
		rule = rule[5:]
	}
	segments := 0
	for segment := range strings.SplitSeq(rule, "@") {
		if ctx.Err() != nil {
			return s.Slice(0, 0)
		}
		segments++
		if segments > maxRuleSegments {
			return s.Slice(0, 0)
		}
		segment = strings.TrimSpace(segment)
		if segment == "" {
			continue
		}
		if strings.HasPrefix(segment, "text.") {
			look := strings.TrimPrefix(segment, "text.")
			s = s.Find("a").FilterFunction(func(_ int, a *goquery.Selection) bool { return strings.Contains(strings.TrimSpace(a.Text()), look) })
			continue
		}
		idx, selected := 0, false
		var excludes []string
		if match := excludeSelector.FindStringSubmatch(segment); len(match) > 0 {
			segment = match[1]
			excludes = strings.Split(match[2], ":")
		}
		if match := positionSelector.FindStringSubmatch(segment); len(match) > 0 {
			if n, err := strconv.Atoi(match[2]); err == nil {
				segment = match[1]
				idx = n
				selected = true
			}
		}
		switch {
		case strings.HasPrefix(segment, "class."):
			name := strings.Fields(strings.TrimPrefix(segment, "class."))
			segment = "." + strings.Join(name, ".")
		case strings.HasPrefix(segment, "id."):
			segment = "#" + strings.TrimPrefix(segment, "id.")
		case strings.HasPrefix(segment, "tag."):
			segment = strings.TrimPrefix(segment, "tag.")
		}
		sel, err := compileSelector(segment)
		if err != nil {
			return s.Slice(0, 0)
		}
		raw := s.FindMatcher(sel)
		if raw.Length() == 0 {
			raw = s.FilterMatcher(sel)
		}
		if len(excludes) > 0 {
			skip := map[int]bool{}
			for _, v := range excludes {
				if n, err := strconv.Atoi(v); err == nil {
					if n < 0 {
						n += raw.Length()
					}
					skip[n] = true
				}
			}
			raw = raw.FilterFunction(func(i int, _ *goquery.Selection) bool { return !skip[i] })
		}
		if selected {
			raw = raw.Eq(idx)
		}
		s = raw
	}
	return s
}

func valueRule(ctx context.Context, s *goquery.Selection, rule string, body bool) string {
	branches := 0
	return valueRuleBounded(ctx, s, rule, body, &branches)
}

func splitRuleOperator(rule, op string) ([]string, bool) {
	if !strings.Contains(rule, op) {
		return nil, false
	}
	var parts []string
	start, paren, bracket := 0, 0, 0
	inRegex, escaped := false, false
	for i := 0; i < len(rule); i++ {
		if escaped {
			escaped = false
			continue
		}
		ch := rule[i]
		if ch == '\\' && inRegex {
			escaped = true
			continue
		}
		if !inRegex && ch == '#' && i+1 < len(rule) && rule[i+1] == '#' {
			inRegex = true
			i++
			continue
		}
		if inRegex {
			switch ch {
			case '[':
				if bracket == 0 {
					bracket = 1
				}
			case ']':
				if bracket > 0 {
					bracket = 0
				}
			case '(':
				if bracket == 0 {
					paren++
				}
			case ')':
				if bracket == 0 && paren > 0 {
					paren--
				}
			}
		}
		if paren == 0 && bracket == 0 && strings.HasPrefix(rule[i:], op) {
			parts = append(parts, rule[start:i])
			if len(parts) >= maxRuleBranches {
				return nil, true
			}
			i += len(op) - 1
			start = i + 1
			inRegex = false
		}
	}
	if len(parts) == 0 {
		return nil, false
	}
	return append(parts, rule[start:]), true
}

func valueRuleBounded(ctx context.Context, s *goquery.Selection, rule string, body bool, branches *int) string {
	if ctx.Err() != nil || strings.TrimSpace(rule) == "" || len(rule) > 4096 {
		return ""
	}
	for _, mode := range []string{"||", "&&"} {
		parts, found := splitRuleOperator(rule, mode)
		if !found {
			continue
		}
		if parts == nil || len(parts) > maxRuleBranches {
			return ""
		}
		var value strings.Builder
		for _, field := range parts {
			if ctx.Err() != nil {
				return ""
			}
			*branches++
			if *branches > maxRuleBranches {
				return ""
			}
			if v := valueRuleBounded(ctx, s, field, body, branches); v != "" {
				if value.Len()+len(v)+1 > maxChapterText*2 {
					return ""
				}
				if value.Len() != 0 {
					value.WriteByte('\n')
				}
				value.WriteString(v)
				if mode == "||" {
					break
				}
			}
		}
		return value.String()
	}
	sel, remainder, _ := strings.Cut(rule, "##")
	sel = strings.TrimSpace(sel)
	if unsupported.MatchString(sel) {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(sel), "@css:") {
		sel = sel[5:]
	}
	path, op := "", sel
	if i := strings.LastIndex(sel, "@"); i >= 0 {
		path, op = sel[:i], sel[i+1:]
	}
	op = strings.TrimSpace(op)
	knownAttr := op == "href" || op == "src" || op == "content" || op == "value" || strings.HasPrefix(op, "data-")
	switch {
	case op == "text" || op == "allText" || op == "ownText" || op == "textNodes" || op == "html":
	case knownAttr || (path != "" && attribute.MatchString(op)):
	default:
		path, op = sel, "text"
	}
	if path != "" {
		s = selectRule(ctx, s, path)
	}
	if s.Length() == 0 {
		return ""
	}
	if body {
		var lines []string
		size := 0
		for i, node := range s.Nodes {
			if ctx.Err() != nil {
				return ""
			}
			var text string
			switch op {
			case "ownText":
				text = strings.TrimSpace(ownNodeText(node))
			case "text", "allText", "textNodes", "html":
				_, text = htmlText(node)
			default:
				text, _ = s.Eq(i).Attr(op)
				text = strings.TrimSpace(text)
			}
			size += len(text) + 1
			if size > maxChapterText*2 {
				return ""
			}
			if text != "" {
				lines = append(lines, text)
			}
		}
		return applyReplace(strings.Join(lines, "\n"), remainder)
	}
	var result string
	switch op {
	case "ownText":
		result = ownNodeText(s.First().Nodes[0])
	case "text", "allText", "textNodes", "html":
		result = s.First().Text()
	default:
		result, _ = s.First().Attr(op)
	}
	return strings.TrimSpace(applyReplace(result, remainder))
}

func ownNodeText(node *html.Node) string {
	if node == nil {
		return ""
	}
	var out strings.Builder
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.TextNode {
			out.WriteString(child.Data)
		}
	}
	return out.String()
}

func parseReplaceRule(rule string) (expr, replacement string, firstOnly, ok bool) {
	if strings.TrimSpace(rule) == "" {
		return "", "", false, false
	}
	if trimmed := strings.TrimLeftFunc(rule, unicode.IsSpace); strings.HasPrefix(trimmed, "##") {
		rule = strings.TrimPrefix(trimmed, "##")
	}
	if rule == "" {
		return "", "", false, false
	}
	expr, rest, hasSep := strings.Cut(rule, "##")
	if !hasSep {
		expr = strings.TrimRightFunc(expr, unicode.IsSpace)
	}
	if expr == "" {
		return "", "", false, false
	}
	if hasSep {
		switch {
		case rest == "#":
			firstOnly = true
		case strings.HasSuffix(rest, "###"):
			firstOnly = true
			replacement = strings.TrimSuffix(rest, "###")
		default:
			replacement = rest
		}
	}
	return expr, replacement, firstOnly, true
}

func applyReplace(text, rule string) string {
	expr, replacement, firstOnly, ok := parseReplaceRule(rule)
	if !ok {
		return text
	}
	if len(expr) > 2500 || len(replacement) > 128 || len(text) > maxChapterText*2 {
		return text
	}
	r, err := compileRegexp(expr)
	if err != nil {
		return text
	}
	if firstOnly {
		m := r.FindStringSubmatchIndex(text)
		if m == nil {
			return text
		}
		if replacement == "" {
			return text[:m[0]] + text[m[1]:]
		}
		const maxReplaced = maxChapterText * 2
		tailLen := len(text) - m[1]
		expandedLen := expandedReplaceLen(r, replacement, m)
		if m[0] > maxReplaced || expandedLen > maxReplaced-m[0] || tailLen > maxReplaced-m[0]-expandedLen {
			return text
		}
		out := make([]byte, 0, m[0]+expandedLen+tailLen)
		out = append(out, text[:m[0]]...)
		out = r.ExpandString(out, replacement, text, m)
		if len(out) > maxReplaced-tailLen {
			return text
		}
		return string(append(out, text[m[1]:]...))
	}
	if replacement == "" {
		return r.ReplaceAllLiteralString(text, "")
	}
	matches := r.FindAllStringSubmatchIndex(text, 10001)
	if len(matches) > 10000 {
		return text
	}
	const maxReplaced = maxChapterText * 2
	out := make([]byte, 0, len(text))
	last := 0
	for _, m := range matches {
		prefixLen := m[0] - last
		expandedLen := expandedReplaceLen(r, replacement, m)
		if prefixLen > maxReplaced-len(out) || expandedLen > maxReplaced-len(out)-prefixLen {
			return text
		}
		out = append(out, text[last:m[0]]...)
		out = r.ExpandString(out, replacement, text, m)
		if len(out) > maxReplaced {
			return text
		}
		last = m[1]
	}
	if len(text)-last > maxReplaced-len(out) {
		return text
	}
	return string(append(out, text[last:]...))
}

func extractExpandRef(str string) (name string, num int, consumed int, ok bool) {
	if len(str) < 2 || str[0] != '$' {
		return "", 0, 0, false
	}
	brace := false
	i := 1
	if str[1] == '{' {
		brace = true
		i = 2
	}
	start := i
	for i < len(str) {
		r, size := utf8.DecodeRuneInString(str[i:])
		if r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			break
		}
		i += size
	}
	if i == start {
		return "", 0, 0, false
	}
	name = str[start:i]
	if brace {
		if i >= len(str) || str[i] != '}' {
			return "", 0, 0, false
		}
		i++
	}
	num = 0
	for j := 0; j < len(name); j++ {
		if name[j] < '0' || name[j] > '9' || num >= 1e8 {
			num = -1
			break
		}
		num = num*10 + int(name[j]-'0')
	}
	if name[0] == '0' && len(name) > 1 {
		num = -1
	}
	return name, num, i, true
}

func expandedReplaceLen(r *regexp.Regexp, template string, match []int) int {
	total := 0
	for i := 0; i < len(template); {
		j := strings.IndexByte(template[i:], '$')
		if j < 0 {
			return total + len(template) - i
		}
		total += j
		i += j
		if i+1 < len(template) && template[i+1] == '$' {
			total++
			i += 2
			continue
		}
		name, num, consumed, ok := extractExpandRef(template[i:])
		if !ok {
			total++
			i++
			continue
		}
		i += consumed
		if num >= 0 {
			if 2*num+1 < len(match) && match[2*num] >= 0 {
				total += match[2*num+1] - match[2*num]
			}
			continue
		}
		for idx, sub := range r.SubexpNames() {
			if sub == name && 2*idx+1 < len(match) && match[2*idx] >= 0 {
				total += match[2*idx+1] - match[2*idx]
				break
			}
		}
	}
	return total
}
