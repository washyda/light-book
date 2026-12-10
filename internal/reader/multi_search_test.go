package reader

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"light-book/internal/catalog"
	"light-book/internal/database"
)

func addSearchSource(t testing.TB, st *catalog.Store, name, host string, enabled bool) catalog.Source {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"bookSourceName": name, "bookSourceUrl": "https://" + host, "enabled": enabled,
		"searchUrl": "/search?q={{key}}",
		"ruleSearch": map[string]string{
			"bookList": "article.result", "bookUrl": "a@href", "name": "a@text", "author": ".author@text", "intro": "p@text",
		},
		"ruleToc":     map[string]string{"chapterList": "#chapters a", "chapterName": "text", "chapterUrl": "href"},
		"ruleContent": map[string]string{"content": "#text@text"},
	})
	if err != nil {
		t.Fatal(err)
	}
	source, err := st.Save("", raw)
	if err != nil {
		t.Fatal(err)
	}
	return source
}

func newSearchTestEngine(t testing.TB) *Engine {
	t.Helper()
	db, err := database.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st, err := catalog.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	return NewEngine(st)
}

func searchHTML(status int, body string, r *http.Request) *http.Response {
	return &http.Response{
		StatusCode: status, Header: http.Header{"Content-Type": {"text/html; charset=utf-8"}},
		Body: io.NopCloser(strings.NewReader(body)), Request: r,
	}
}

func searchRow(path, title, author, intro string) string {
	return fmt.Sprintf(`<article class="result"><a href="%s">%s</a><em class="author">%s</em><p>%s</p></article>`, path, title, author, intro)
}

func TestSearchCandidatesFollowCatalogEdits(t *testing.T) {
	e := newSearchTestEngine(t)
	ctx := t.Context()
	if got := e.searchCandidates(ctx); len(got) != 0 {
		t.Fatalf("initial candidates: %d", len(got))
	}
	source := addSearchSource(t, e.catalog, "test", "test.example", true)
	before := e.searchCandidates(ctx)
	if len(before) != 1 {
		t.Fatalf("after insert: %d", len(before))
	}
	_, raw, err := e.catalog.Get(source.ID)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(raw), "article.result", "article.search-hit", 1)
	if _, err := e.catalog.Save(source.ID, []byte(changed)); err != nil {
		t.Fatal(err)
	}
	after := e.searchCandidates(ctx)
	if len(after) != 1 || after[0].rules.Search.List != "article.search-hit" || before[0].revision == after[0].revision {
		t.Fatal("rule change did not refresh the candidate and its hit-cache key")
	}
	if _, err := e.catalog.SetEnabled(source.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := e.searchCandidates(ctx); len(got) != 0 {
		t.Fatalf("disabled source still available: %d", len(got))
	}
}

func TestSearchAllGroupsAndRanksSuccessfulSources(t *testing.T) {
	engine := newSearchTestEngine(t)
	a := addSearchSource(t, engine.catalog, "甲", "alpha.example", true)
	b := addSearchSource(t, engine.catalog, "乙", "beta.example", true)
	addSearchSource(t, engine.catalog, "错误", "bad.example", true)
	addSearchSource(t, engine.catalog, "禁用", "disabled.example", false)
	if _, err := engine.catalog.Save("", []byte(`{"bookSourceName":"动态","bookSourceUrl":"https://js.example","searchUrl":"@js:run();"}`)); err != nil {
		t.Fatal(err)
	}

	var inFlight, peak atomic.Int64
	alphaStarted := make(chan struct{})
	betaStarted := make(chan struct{})
	engine.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		n := inFlight.Add(1)
		for previous := peak.Load(); n > previous && !peak.CompareAndSwap(previous, n); previous = peak.Load() {
		}
		defer inFlight.Add(-1)
		if req.URL.Path != "/search" || req.URL.Query().Get("q") != "星海" {
			return nil, fmt.Errorf("unexpected URL %s", req.URL)
		}
		switch req.URL.Hostname() {
		case "alpha.example":
			close(alphaStarted)
			select {
			case <-betaStarted:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
			body := searchRow("/a", "《星海》", "作 者：陈 Ａ", "") +
				searchRow("/a-other", "星海", "陈 A", "") +
				searchRow("/unknown", "星海", "佚名", "") +
				searchRow("/longer", "星海迷航", "乔", "")
			return searchHTML(200, body, req), nil
		case "beta.example":
			select {
			case <-alphaStarted:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
			close(betaStarted)
			body := searchRow("/b", "星海", "陈 a", "合并后保留的简介") +
				searchRow("/other", "星海", "陈 B", "") +
				searchRow("/unknown", "星海", "佚名", "")
			return searchHTML(200, body, req), nil
		case "bad.example":
			return searchHTML(503, "", req), nil
		default:
			t.Errorf("disabled or incompatible source was fetched: %s", req.URL)
			return nil, errors.New("invalid fixture")
		}
	})

	out, err := engine.SearchAll(context.Background(), "reader-1", " 星海 ")
	if err != nil {
		t.Fatal(err)
	}
	if out.Available != 3 || out.Searched != 2 || out.Failed != 1 || len(out.Results) != 5 {
		t.Fatalf("unexpected aggregate result: %+v", out)
	}
	if peak.Load() < 2 {
		t.Fatal("sources were not fetched in parallel")
	}
	first := out.Results[0]
	if !SameBook(first.Title, first.Author, "星海", "陈 A") || first.Intro != "合并后保留的简介" || len(first.Variants) != 2 {
		t.Fatalf("exact duplicate not grouped first: %+v", first)
	}
	expected := map[string]string{a.ID: a.Name, b.ID: b.Name}
	for _, variant := range first.Variants {
		if expected[variant.SourceID] != variant.SourceName {
			t.Fatalf("source label missing for %s", variant.SourceID)
		}
		ticket, err := engine.openTicket("reader-1", variant.Ticket)
		if err != nil || ticket.Source != variant.SourceID {
			t.Fatalf("invalid ticket: %+v %v", ticket, err)
		}
		if _, err := engine.openTicket("different-reader", variant.Ticket); !errors.Is(err, ErrInvalid) {
			t.Fatalf("ticket not bound to the reader: %v", err)
		}
	}
	if got := out.Results[len(out.Results)-1].Title; got != "星海迷航" {
		t.Fatalf("prefix result ranked ahead of exact title: %q", got)
	}
}

func TestSearchRelevancePrioritizesExactAndCombinedMatches(t *testing.T) {
	for _, tc := range []struct {
		query, title, author string
		want                 int
	}{
		{"星海", "《星海》", "陈 A", 100},
		{"星海：归途", "星海·归途", "陈 A", 98},
		{"星海 陈 A", "星海", "作者：陈 A", 96},
		{"陈 A 星海", "星海", "陈 A", 96},
		{"星海", "星海纪事", "陈 A", 85},
		{"星海", "归途", "星海", 80},
		{"星海", "穿越星海", "陈 A", 75},
		{"星海", "日落", "陈 A", 0},
	} {
		book, _ := identifyBook(tc.title, tc.author)
		if got := newSearchQuery(tc.query).relevance(book); got != tc.want {
			t.Errorf("relevance(%q, %q, %q) = %d, want %d", tc.query, tc.title, tc.author, got, tc.want)
		}
	}
}

func TestSearchAllDeadlineReturnsPartialAndCancels(t *testing.T) {
	engine := newSearchTestEngine(t)
	addSearchSource(t, engine.catalog, "快源", "fast.example", true)
	addSearchSource(t, engine.catalog, "慢源", "slow.example", true)

	started := make(chan struct{})
	stopped := make(chan struct{})
	engine.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		if req.URL.Hostname() == "slow.example" {
			close(started)
			<-req.Context().Done()
			close(stopped)
			return nil, req.Context().Err()
		}
		select {
		case <-started:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
		return searchHTML(200, searchRow("/good", "山海", "小白", ""), req), nil
	})

	out, err := engine.searchAll(context.Background(), "reader", "山海", 180*time.Millisecond)
	if err != nil || out.Available != 2 || out.Searched != 1 || out.Failed != 1 || len(out.Results) != 1 {
		t.Fatalf("deadline incorrectly discarded the successful source: %+v %v", out, err)
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("source continued running after deadline")
	}
}

func TestSearchAllEmptyAndInvalid(t *testing.T) {
	engine := newSearchTestEngine(t)
	out, err := engine.SearchAll(context.Background(), "reader", "unknown")
	if err != nil || out.Available != 0 || out.Results == nil || len(out.Results) != 0 {
		t.Fatalf("empty catalog should have a non-null empty result: %+v %v", out, err)
	}
	for _, keyword := range []string{"　\t ", strings.Repeat("光", 81)} {
		if _, err := engine.SearchAll(context.Background(), "reader", keyword); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid query was accepted: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := engine.SearchAll(ctx, "reader", "unknown"); !errors.Is(err, context.Canceled) {
		t.Fatalf("caller cancellation was not respected: %v", err)
	}
}

func TestSameBookUsesConservativeIdentity(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		aTitle, aAuthor, bTitle, bAuthor string
		want                             bool
	}{
		{" 《星 海》 ", "作 者：王 也", "星海", "王也", true},
		{"ＰＲＯＪＥＣＴ  42", "author: Ａlfa", "Project 42", "alfa", true},
		{"The Man", "Lee", "Theman", "Lee", false},
		{"海", "佚名", "海", "匿名", false},
		{"海", "", "海", "南", false},
		{"海", "南", "海", "北", false},
		{"海 2", "南", "海 3", "南", false},
	} {
		if got := SameBook(tc.aTitle, tc.aAuthor, tc.bTitle, tc.bAuthor); got != tc.want {
			t.Errorf("SameBook(%q,%q,%q,%q) = %v, want %v", tc.aTitle, tc.aAuthor, tc.bTitle, tc.bAuthor, got, tc.want)
		}
	}
}

func TestSearchAllUpdatesEmitUsableResultsBeforeCompletion(t *testing.T) {
	engine := newSearchTestEngine(t)
	first := addSearchSource(t, engine.catalog, "Alpha", "first.example", true)
	fast := addSearchSource(t, engine.catalog, "Zulu", "fast.example", true)
	advance := make(chan struct{})
	engine.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		if req.URL.Hostname() == "first.example" {
			select {
			case <-advance:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
		}
		return searchHTML(200, searchRow("/edition", "纸上星海", "作者：南风", ""), req), nil
	})
	var updates []SearchUpdate
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := engine.SearchAllUpdates(ctx, "reader", "纸上星海", func(update SearchUpdate) error {
		updates = append(updates, update)
		if len(updates) == 2 && !update.Complete && len(update.Results) != 0 {
			close(advance)
		}
		return nil
	})
	if err != nil || len(updates) != 3 || len(out.Results) != 1 {
		t.Fatalf("expected initial, partial and complete updates: %+v %+v %v", updates, out, err)
	}
	initial, partial, finished := updates[0], updates[1], updates[2]
	if initial.Complete || initial.Available != 2 || initial.Searched != 0 || len(initial.Results) != 0 {
		t.Fatalf("invalid initial snapshot: %+v", initial)
	}
	if partial.Complete || partial.Searched != 1 || partial.Failed != 0 || len(partial.Results) != 1 || len(partial.Results[0].Variants) != 1 ||
		partial.Results[0].Variants[0].SourceID != fast.ID {
		t.Fatalf("stream failed to emit the fast source immediately: %+v", partial)
	}
	if _, err := engine.openTicket("reader", partial.Results[0].Variants[0].Ticket); err != nil {
		t.Fatalf("interim result is unusable: %v", err)
	}
	if !finished.Complete || finished.Failed != 0 || finished.Searched != 2 || len(finished.Results[0].Variants) != 2 ||
		finished.Results[0].Variants[0].SourceID != first.ID || finished.Results[0].ID != partial.Results[0].ID ||
		finished.Results[0].ID != out.Results[0].ID {
		t.Fatalf("incorrect completion, order or stable ID: %+v", finished)
	}
}

func TestSearchAllStopsWhenStreamWriterStops(t *testing.T) {
	engine := newSearchTestEngine(t)
	addSearchSource(t, engine.catalog, "快速书源", "fast.example", true)
	addSearchSource(t, engine.catalog, "慢速书源", "slow.example", true)
	started := make(chan struct{})
	stopped := make(chan struct{})
	engine.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		if req.URL.Hostname() == "slow.example" {
			close(started)
			<-req.Context().Done()
			close(stopped)
			return nil, req.Context().Err()
		}
		select {
		case <-started:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
		return searchHTML(200, searchRow("/edition", "书海", "云淡", ""), req), nil
	})
	closed := errors.New("writer disconnected")
	_, err := engine.SearchAllUpdates(context.Background(), "reader", "书海", func(update SearchUpdate) error {
		if update.Searched == 1 {
			return closed
		}
		return nil
	})
	if !errors.Is(err, closed) {
		t.Fatalf("callback error lost: %v", err)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("book source request survived disconnect")
	}
}
