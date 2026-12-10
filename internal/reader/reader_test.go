package reader

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"

	"light-book/internal/catalog"
	"light-book/internal/database"
)

func TestTextAndAttributeRules(t *testing.T) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(`<p data-text="甲">山<span>连载中</span>海</p><p data-text="乙">第二<br>段</p><p><b>标签</b></p>`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		rule string
		body bool
		want string
	}{
		{"p@ownText", false, "山海"},
		{"p@text", false, "山连载中海"},
		{"p@ownText##山##星", true, "星海\n第二段"},
		{"p@data-text##甲##丙", true, "丙\n乙"},
		{"p@missing", true, ""},
	} {
		if got := valueRule(t.Context(), doc.Selection, tc.rule, tc.body); got != tc.want {
			t.Errorf("%s (body=%t): got %q, want %q", tc.rule, tc.body, got, tc.want)
		}
	}
}

func TestTXTConsecutiveHeadings(t *testing.T) {
	book, err := ParseFile("书.txt", []byte("序言\n开场\n第一部\n第一卷 山海\n\n第一章 潮生\n正文\n尾章"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Chapter{{Title: "序言", Text: "开场"}, {Title: "第一章 潮生", Text: "第一部\n第一卷 山海\n正文"}, {Title: "尾章", Text: "尾章"}}
	if !slices.Equal(book.Chapters, want) {
		t.Fatalf("got %+v, want %+v", book.Chapters, want)
	}
}

func TestBookImport(t *testing.T) {
	txt, err := ParseFile("雨夜.txt", []byte("第一章 夜雨\n小雨打湿屋檐。\n\n第二章 熄灯\n那一盏灯还亮着。"))
	if err != nil || len(txt.Chapters) != 2 || txt.Chapters[1].Title != "第二章 熄灯" {
		t.Fatalf("%+v %v", txt, err)
	}
	var buffer bytes.Buffer
	zipper := zip.NewWriter(&buffer)
	for name, raw := range map[string]string{
		"META-INF/container.xml": "<container><rootfiles><rootfile full-path='OEBPS/book.opf'/></rootfiles></container>",
		"OEBPS/book.opf":         "<package><metadata><title>纸上灯火</title><creator>阿雨</creator></metadata><manifest><item id='one' href='one.xhtml'/></manifest><spine><itemref idref='one'/></spine></package>",
		"OEBPS/one.xhtml":        "<html><head><title>ignored</title></head><body><h1>夜</h1><p>光还在。</p><script>should never appear</script></body></html>",
	} {
		file, err := zipper.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(file, raw); err != nil {
			t.Fatal(err)
		}
	}
	if err := zipper.Close(); err != nil {
		t.Fatal(err)
	}
	epub, err := ParseFile("book.epub", buffer.Bytes())
	if err != nil || epub.Title != "纸上灯火" || len(epub.Chapters) != 1 || epub.Chapters[0].Text != "夜\n光还在。" {
		t.Fatalf("%+v %v", epub, err)
	}
}

type fakeHTTP func(*http.Request) (*http.Response, error)

func (f fakeHTTP) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestStaticRulesSearchAndRead(t *testing.T) {
	db, err := database.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st, err := catalog.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	source := map[string]any{
		"bookSourceName": "示例静态源", "bookSourceUrl": "https://books.example",
		"searchUrl":    "/search?q={{key}}&p={{page}}",
		"ruleSearch":   map[string]string{"bookList": "class.result", "bookUrl": "tag.a.0@href", "name": "a@text", "author": ".author@text##作者："},
		"ruleBookInfo": map[string]string{"tocUrl": ".toc@href"},
		"ruleToc":      map[string]string{"chapterList": "id.catalog@tag.li@tag.a", "chapterName": "text", "chapterUrl": "href"},
		"ruleContent":  map[string]string{"content": "@css:#main@html", "replaceRegex": "##广告内容"},
	}
	raw, _ := json.Marshal(source)
	created, err := st.Save("", raw)
	if err != nil {
		t.Fatal(err)
	}
	engine := NewEngine(st)
	engine.client.Transport = fakeHTTP(func(r *http.Request) (*http.Response, error) {
		pages := map[string]string{
			"/search":  "<div class='result'><a href='/book'>山间夜话</a><i class='author'>作者：小白</i></div>",
			"/book":    "<a class='toc' href='/catalog'>目录</a>",
			"/catalog": "<ul id='catalog'><li><a href='/chapter'>第一章</a></li></ul>",
			"/chapter": "<main id='main'><p>夜色渐沉。</p><script>secret js</script><p>广告内容</p></main>",
		}
		if r.URL.Path == "/search" && (r.URL.Query().Get("q") != "夜话" || r.URL.Query().Get("p") != "1") {
			t.Fatalf("bad search URL: %s", r.URL)
		}
		text, ok := pages[r.URL.Path]
		if !ok {
			t.Fatalf("unexpected request: %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html; charset=utf-8"}}, Body: io.NopCloser(strings.NewReader(text)), Request: r}, nil
	})
	if len(engine.Sources(t.Context())) != 1 {
		t.Fatal("valid source not discovered")
	}
	items, err := engine.Search(context.Background(), "user1", created.ID, "夜话")
	if err != nil || len(items) != 1 || items[0].Author != "小白" {
		t.Fatalf("%+v %v", items, err)
	}
	if _, err := engine.openTicket("user2", items[0].Ticket); err != ErrInvalid {
		t.Fatal("ticket leaked between users")
	}
	ticket, err := engine.openTicket("user1", items[0].Ticket)
	if err != nil {
		t.Fatal(err)
	}
	book, err := engine.openLocation(context.Background(), ticket.Title, ticket.Author, bookLocation{sourceID: ticket.Source, address: ticket.URL})
	if err != nil || len(book.Chapters) != 1 {
		t.Fatalf("%+v %v", book, err)
	}
	ch, err := engine.ReadChapter(context.Background(), book.SourceID, book.Chapters[0])
	if err != nil || ch.Text != "夜色渐沉。" {
		t.Fatalf("%+v %v", ch, err)
	}
}

func TestSourceFetchTargetValidation(t *testing.T) {
	for _, addr := range []string{"127.0.0.1", "10.0.3.2", "172.16.2.2", "192.168.0.2", "169.254.169.254", "100.72.3.1", "198.18.1.9", "::1", "fe80::1", "::ffff:192.168.1.1", "64:ff9b::7f00:1"} {
		if allowedIP(netip.MustParseAddr(addr)) {
			t.Fatalf("unexpected allowed address: %s", addr)
		}
	}
	for _, addr := range []string{"1.1.1.1", "2606:4700:4700::1111"} {
		if !allowedIP(netip.MustParseAddr(addr)) {
			t.Fatalf("valid address was denied: %s", addr)
		}
	}
}
