package reader

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestChapterPartsStopAtTheNextTocEntry(t *testing.T) {
	var r rules
	r.Content.Text = "#content@html"
	r.Content.Next = ".page-next@href"
	e := NewEngine(nil)
	var requested []string
	e.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		requested = append(requested, req.URL.Path)
		source := map[string]string{
			"/story/7":   `<div id="content">章节上半段。</div><a class="page-next" href="7_2">下一页</a>`,
			"/story/7_2": `<div id="content">这一句是章末。</div><a class="page-next" href="8#top">下一章</a>`,
		}
		body, ok := source[req.URL.Path]
		if !ok {
			t.Fatalf("chapter reader followed an out-of-chapter link: %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html; charset=utf-8"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})
	u, _ := url.Parse("https://books.example/story/7")
	ch, err := e.readSourceChapter(context.Background(), r, u, Chapter{Title: "第七章", URL: u.String(), nextURL: "https://books.example/story/8"})
	if err != nil || ch.Text != "章节上半段。\n这一句是章末。" || !reflect.DeepEqual(requested, []string{"/story/7", "/story/7_2"}) {
		t.Fatalf("chapter=%+v requests=%v err=%v", ch, requested, err)
	}
	requested = nil
	ch, err = e.readSourceChapter(context.Background(), r, u, Chapter{Title: "第七章", URL: u.String()})
	if err != nil || ch.Text != "章节上半段。" || !reflect.DeepEqual(requested, []string{"/story/7"}) {
		t.Fatalf("an unbounded chapter must not follow a possibly unrelated link: %+v %v %v", ch, requested, err)
	}
}
