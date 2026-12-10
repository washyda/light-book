package reader

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"light-book/internal/catalog"
	"light-book/internal/database"
)

func TestCoverAddressRequiresSafeSourceURL(t *testing.T) {
	base := sourceURLForTest(t, "https://books.example/detail/")
	for input, expected := range map[string]string{
		"cover.jpg#anything":             "https://books.example/detail/cover.jpg",
		"https://cdn.example/cover.jpg":  "https://cdn.example/cover.jpg",
		"//cdn.example/cover.jpg":        "https://cdn.example/cover.jpg",
		"http://books.example/cover.jpg": "",
		"https://a.internal/cover.jpg":   "",
		"https://127.0.0.1/cover.jpg":    "",
		"https://cdn.example:81/a.jpg":   "",
		"https://a:b@cdn.example/a.jpg":  "",
		"javascript:alert(1)":            "",
		"data:image/svg+xml,blob":        "",
	} {
		if got := coverAddress(base, input); got != expected {
			t.Errorf("cover address %q: got %q, want %q", input, got, expected)
		}
	}
}

func TestReaderCoverUsesSignedResultsAndBackfillsOnlyOwnedBooks(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	sources, err := catalog.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := store.CreateAccount("cover-reader", "", "cover-test-password")
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateAccount("other-cover-reader", "", "cover-test-password")
	if err != nil {
		t.Fatal(err)
	}
	source, err := sources.Save("", []byte(`{
	  "bookSourceName":"封面测试", "bookSourceUrl":"https://books.example",
	  "searchUrl":"/search?q={{key}}",
	  "ruleSearch":{"bookList":".result","bookUrl":"a@href","name":"a@text","author":"b@text","coverUrl":"img@data-src"},
	  "ruleToc":{"chapterList":"#toc a","chapterName":"text","chapterUrl":"href"},
	  "ruleContent":{"content":"main@text"}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	e := NewEngine(sources)
	var pngBody bytes.Buffer
	if err := png.Encode(&pngBody, image.NewNRGBA(image.Rect(0, 0, 510, 810))); err != nil {
		t.Fatal(err)
	}
	pngBody.WriteString("must not be served")
	counts := map[string]int{}
	e.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		counts[req.URL.Path]++
		if req.Header.Get("Cookie") != "" || req.Header.Get("Referer") != "" || req.Header.Get("Authorization") != "" {
			t.Fatalf("private headers escaped: %v", req.Header)
		}
		switch req.URL.Path {
		case "/search":
			return searchHTML(200, `<div class="result"><a href="/new">星光</a><b>阿风</b><img data-src="/search.png"></div>`, req), nil
		case "/new":
			return searchHTML(200, `<nav id="toc"><a href="/chapter">第一章</a></nav>`, req), nil
		case "/old":
			return searchHTML(200, `<meta property="og:image" content="https://cdn.example/old.png"><nav id="toc"><a href="/chapter">第一章</a></nav>`, req), nil
		case "/search.png", "/old.png":
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(pngBody.Bytes())), Request: req}, nil
		case "/not-image":
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)), Request: req}, nil
		default:
			t.Fatalf("unexpected request %s", req.URL)
			return nil, nil
		}
	})
	results, err := e.SearchAll(ctx, owner.ID, "星光")
	if err != nil || len(results.Results) != 1 || results.Results[0].Cover == "" {
		t.Fatalf("missing search cover: %+v, %v", results, err)
	}
	result := results.Results[0]
	for _, bad := range []struct{ uid, key string }{
		{other.ID, result.Cover}, {owner.ID, result.Variants[0].Ticket}, {owner.ID, result.Cover + "tampered"},
		{owner.ID, e.coverTicket(owner.ID, source.ID, "https://books.example/search.png", time.Now().Add(-time.Minute).Unix())},
	} {
		if _, err := e.SearchCover(ctx, bad.uid, bad.key); !errors.Is(err, ErrNotFound) {
			t.Fatal("invalid cover key accepted", err)
		}
	}
	if counts["/search.png"] != 0 {
		t.Fatal("invalid cover key fetched network")
	}
	data, err := e.SearchCover(ctx, owner.ID, result.Cover)
	config, format, decodeErr := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || decodeErr != nil || format != "jpeg" || config.Height != 640 || bytes.Contains(data, []byte("must not be served")) {
		t.Fatalf("cover not sanitized: %v %v %s %v", err, decodeErr, format, config)
	}
	shelf, _, err := e.AddOnlineBook(ctx, store, owner.Username, owner.ID, result.Variants[0].Ticket, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cover, err := e.ShelfCover(ctx, store, owner.Username, shelf.ID); err != nil || !bytes.Equal(data, cover) || counts["/search.png"] != 1 {
		t.Fatalf("shelf didn't preserve search cover: %v", err)
	}
	legacy, _, err := store.saveOnlineBook(ctx, owner.Username, Book{Title: "之前收藏", Format: "在线", SourceID: source.ID, Chapters: []Chapter{{Title: "第一章", URL: "https://books.example/chapter"}}}, []bookLocation{{source.ID, "https://books.example/old"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ShelfCover(ctx, store, other.Username, legacy.ID); !errors.Is(err, ErrNotFound) || counts["/old"] != 0 {
		t.Fatal("other reader could fetch owned cover")
	}
	for range 2 {
		if _, err := e.ShelfCover(ctx, store, owner.Username, legacy.ID); err != nil {
			t.Fatal(err)
		}
	}
	if counts["/old"] != 1 || counts["/old.png"] != 1 {
		t.Fatal("legacy cover not backfilled/cached", counts)
	}
	bad := e.coverTicket(owner.ID, source.ID, "https://books.example/not-image", time.Now().Add(time.Minute).Unix())
	if _, err := e.SearchCover(ctx, owner.ID, bad); !errors.Is(err, ErrNotFound) {
		t.Fatal("non-raster response accepted")
	}
}
