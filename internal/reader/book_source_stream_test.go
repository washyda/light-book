package reader

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"light-book/internal/catalog"
	"light-book/internal/database"
)

func sourceSwitchFixture(t *testing.T) (*Store, *Engine, Account, Account) {
	t.Helper()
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
	a, err := store.CreateAccount("source-stream-a", "", "source-stream-a-password")
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.CreateAccount("source-stream-b", "", "source-stream-b-password")
	if err != nil {
		t.Fatal(err)
	}
	return store, NewEngine(sources), a, b
}

func TestBookSourceStreamPublishesChoicesAndReadyRowsBeforeSlowCatalog(t *testing.T) {
	store, engine, a, b := sourceSwitchFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	original := addSearchSource(t, engine.catalog, "原源", "main-stream.example", true)
	fast := addSearchSource(t, engine.catalog, "快源", "fast-stream.example", true)
	slow := addSearchSource(t, engine.catalog, "慢源", "slow-stream.example", true)
	book, _, err := store.saveOnlineBook(ctx, a.Username, Book{Title: "请君听雨", Author: "林岚", Format: "在线", SourceID: original.ID, Chapters: []Chapter{{Title: "第一章 雨来"}}},
		[]bookLocation{{original.ID, original.URL + "/book"}, {fast.ID, fast.URL + "/book"}, {slow.ID, slow.URL + "/book"}})
	if err != nil {
		t.Fatal(err)
	}
	releaseSlow := make(chan struct{})
	var networkCalls atomic.Int32
	engine.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		networkCalls.Add(1)
		if req.URL.Hostname() == "slow-stream.example" {
			select {
			case <-releaseSlow:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
		}
		return searchHTML(200, `<nav id="chapters"><a href="/1">第一章 雨来</a><a href="/2">第二章 晚归</a></nav>`, req), nil
	})
	updates, finished := make(chan BookSourceUpdate, 8), make(chan error, 1)
	go func() {
		finished <- engine.StreamBookSources(ctx, store, a.Username, a.ID, book.ID, false, func(update BookSourceUpdate) error {
			updates <- update
			return nil
		})
	}()
	next := func() BookSourceUpdate {
		t.Helper()
		select {
		case update := <-updates:
			return update
		case <-ctx.Done():
			t.Fatal("update delayed behind blocked candidate")
			return BookSourceUpdate{}
		}
	}
	first := next()
	if len(first.Sources) != 3 || first.Sources[0].SourceID != original.ID || first.Sources[0].Chapters != 1 || len(first.Checks) != 0 || first.Complete {
		t.Fatalf("initial choices must not wait for catalog: %+v", first)
	}
	second := next()
	if len(second.Checks) != 1 || second.Checks[0] != (SourceProbeUpdate{SourceID: fast.ID, State: "ready", Chapters: 2}) || len(second.Sources) != 0 || second.Complete {
		t.Fatalf("fast count should be a single update before the slow source: %+v", second)
	}
	close(releaseSlow)
	third := next()
	if len(third.Checks) != 1 || third.Checks[0] != (SourceProbeUpdate{SourceID: slow.ID, State: "ready", Chapters: 2}) || !next().Complete {
		t.Fatalf("unexpected remainder of stream: %+v", third)
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if err := engine.StreamBookSources(ctx, store, b.Username, b.ID, book.ID, true, func(BookSourceUpdate) error {
		return errors.New("another account must not receive any row")
	}); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := engine.StreamBookSources(ctx, store, a.Username, a.ID, book.ID, false, func(BookSourceUpdate) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if calls := networkCalls.Load(); calls != 2 {
		t.Fatalf("opening again should reuse both verified catalogs, made %d requests", calls)
	}
}

func TestLowConfidenceSourceSwitchRequiresConfirmationWithoutWriting(t *testing.T) {
	store, engine, a, _ := sourceSwitchFixture(t)
	ctx := t.Context()
	original := addSearchSource(t, engine.catalog, "原源", "main-confirm.example", true)
	target := addSearchSource(t, engine.catalog, "候选", "next-confirm.example", true)
	book, _, err := store.saveOnlineBook(ctx, a.Username, Book{Title: "请君听雨", Author: "林岚", Format: "在线", SourceID: original.ID, Chapters: []Chapter{{Title: "第一章 雨来"}}},
		[]bookLocation{{original.ID, original.URL + "/book"}, {target.ID, target.URL + "/book"}})
	if err != nil {
		t.Fatal(err)
	}
	var catalogCalls, bodyCalls atomic.Int32
	engine.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/book":
			catalogCalls.Add(1)
			return searchHTML(200, `<nav id="chapters"><a href="/1">第一章 归去</a></nav>`, req), nil
		case "/1":
			bodyCalls.Add(1)
			return searchHTML(200, `<main id="text">候选正文</main>`, req), nil
		default:
			return nil, fmt.Errorf("unexpected request %s", req.URL)
		}
	})
	progress := Progress{Chapter: 0, Position: .6}
	_, err = engine.SwitchBookSourceWithPreview(ctx, store, a.Username, book.ID, target.ID, &book.SourceRevision, &progress, true)
	var confirmation *SourceMatchConfirmation
	if !errors.As(err, &confirmation) || confirmation.Chapter != 0 || confirmation.Title != "第一章 归去" || bodyCalls.Load() != 0 {
		t.Fatalf("expected confirmation before body fetch or save: %+v, %v", confirmation, err)
	}
	unchanged, _, err := store.GetBookDetails(ctx, a.Username, book.ID)
	if err != nil || unchanged.SourceID != original.ID || unchanged.SourceRevision != 0 {
		t.Fatalf("unconfirmed switch changed current source: %+v, %v", unchanged, err)
	}
	switched, err := engine.SwitchBookSourceWithPreview(ctx, store, a.Username, book.ID, target.ID, &book.SourceRevision, &progress, false)
	if err != nil || switched.SourceID != target.ID || switched.Progress.Position != 0 || switched.Preview == nil || switched.Preview.Text != "候选正文" ||
		switched.Preview.SourceRevision != switched.SourceRevision || len(switched.Titles) != 1 || switched.Titles[0] != confirmation.Title || catalogCalls.Load() != 1 || bodyCalls.Load() != 1 {
		t.Fatalf("confirmed switch should commit once, reusing catalog and verifying new body: %+v, %v (%d, %d requests)", switched, err, catalogCalls.Load(), bodyCalls.Load())
	}
}

func TestBookSourceStreamSavesDiscoveredEditionBeforePublishing(t *testing.T) {
	store, engine, a, _ := sourceSwitchFixture(t)
	ctx := t.Context()
	original := addSearchSource(t, engine.catalog, "原源", "main-discovery.example", true)
	newSource := addSearchSource(t, engine.catalog, "新来源", "new-discovery.example", true)
	otherAuthor := addSearchSource(t, engine.catalog, "重名书", "duplicate-discovery.example", true)
	book, _, err := store.saveOnlineBook(ctx, a.Username, Book{Title: "听雨", Author: "林岚", Format: "在线", SourceID: original.ID, Chapters: []Chapter{{Title: "第一章 雨来"}}},
		[]bookLocation{{original.ID, original.URL + "/book"}})
	if err != nil {
		t.Fatal(err)
	}
	engine.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/search":
			author := "林岚"
			if req.URL.Hostname() == "duplicate-discovery.example" {
				author = "另一位作者"
			}
			return searchHTML(200, searchRow("/book", "听雨", author, ""), req), nil
		case "/book":
			return searchHTML(200, `<nav id="chapters"><a href="/1">第一章 雨来</a></nav>`, req), nil
		default:
			return nil, fmt.Errorf("unexpected request %s", req.URL)
		}
	})
	sawNew := false
	err = engine.StreamBookSources(ctx, store, a.Username, a.ID, book.ID, true, func(update BookSourceUpdate) error {
		for _, choice := range update.Sources {
			if choice.SourceID == otherAuthor.ID {
				return fmt.Errorf("wrong author was accepted: %+v", choice)
			}
			if choice.SourceID != newSource.ID {
				continue
			}
			if sawNew {
				return fmt.Errorf("candidate published more than once: %+v", choice)
			}
			sawNew = true
			_, savedLocations, err := store.bookLocations(ctx, a.Username, book.ID)
			if err != nil || !slices.Contains(savedLocations, bookLocation{newSource.ID, newSource.URL + "/book"}) {
				return fmt.Errorf("candidate should be owned and usable before emission: %+v, %v", savedLocations, err)
			}
		}
		return nil
	})
	if err != nil || !sawNew {
		t.Fatalf("new discovery did not stream: %t, %v", sawNew, err)
	}
}

func TestCatalogCacheSeparatesRulesAndRejectsPartialCatalogs(t *testing.T) {
	var cache catalogCache
	var r rules
	r.Toc.List = "css:nav a"
	now := time.Now()
	key := newCatalogCacheKey("source", "https://example.com/book", r)
	partial := Book{tocPartial: true, Chapters: []Chapter{{Title: "一"}}}
	cache.put(key, partial, now)
	if _, found := cache.get(key, now); found {
		t.Fatal("partial catalog must not drive later saves or counts")
	}
	cache.put(key, Book{Title: "Account-specific metadata must not be cached", Chapters: partial.Chapters}, now)
	if cached, found := cache.get(key, now); !found || cached.Title != "" || len(cached.Chapters) != 1 {
		t.Fatalf("unexpected cached book: %+v", cached)
	}
	r.Toc.List = "css:div.content a"
	if _, found := cache.get(newCatalogCacheKey("source", "https://example.com/book", r), now); found {
		t.Fatal("changing directory rules should invalidate previous cache key")
	}
	if _, found := cache.get(key, now.Add(catalogCacheTTL)); found {
		t.Fatal("expired catalog must be refreshed")
	}
}
