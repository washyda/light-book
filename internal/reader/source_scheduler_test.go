package reader

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBackgroundSearchLeavesForegroundCapacity(t *testing.T) {
	engine := newSearchTestEngine(t)
	bg := backgroundSourceContext(context.Background())
	for range sourceBackgroundLimit {
		release, err := engine.acquireSourceJob(bg, false)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
	}
	if _, err := engine.acquireSourceJob(bg, false); !errors.Is(err, ErrNetworkBusy) {
		t.Fatalf("background exceeded its budget: %v", err)
	}
	for range sourceJobLimit - sourceBackgroundLimit {
		release, err := engine.acquireSourceJob(context.Background(), false)
		if err != nil {
			t.Fatalf("foreground capacity unavailable during discovery: %v", err)
		}
		defer release()
	}
	if _, err := engine.acquireSourceJob(context.Background(), false); !errors.Is(err, ErrNetworkBusy) {
		t.Fatalf("global capacity was exceeded: %v", err)
	}
}

func TestSourceDomainGateLimitsAcrossHostsUntilBodiesClose(t *testing.T) {
	engine := newSearchTestEngine(t)
	var entered atomic.Int32
	engine.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		entered.Add(1)
		return searchHTML(200, "source", req), nil
	})
	ready := func(ctx context.Context, subdomain string) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+subdomain+".example.org/books", nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := engine.doSource(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	ctx := context.Background()
	bg := backgroundSourceContext(ctx)
	a := ready(bg, "a")
	defer a.Body.Close()
	b := ready(bg, "b")
	defer b.Body.Close()
	limited, cancel := context.WithTimeout(bg, 35*time.Millisecond)
	defer cancel()
	queued, _ := http.NewRequestWithContext(limited, http.MethodGet, "https://c.example.org/books", nil)
	if _, err := engine.doSource(queued); !errors.Is(err, context.DeadlineExceeded) || entered.Load() != 2 {
		t.Fatalf("different subdomains bypassed the same site's background cap: entered=%d err=%v", entered.Load(), err)
	}
	reading := ready(ctx, "d")
	defer reading.Body.Close()
	if entered.Load() != 3 {
		t.Fatal("same-site foreground request did not get its reserved slot")
	}
	if err := a.Body.Close(); err != nil {
		t.Fatal(err)
	}
	next := ready(bg, "c")
	defer next.Body.Close()
	if entered.Load() != 4 {
		t.Fatal("closing a response did not release site capacity")
	}
}

func TestAggregateSearchUsesWiderFanoutAcrossDistinctSites(t *testing.T) {
	engine := newSearchTestEngine(t)
	for i := range searchWorkers + 2 {
		addSearchSource(t, engine.catalog, fmt.Sprintf("源%02d", i), fmt.Sprintf("source-%02d.example", i), true)
	}
	started := make(chan struct{}, searchWorkers+2)
	advance := make(chan struct{})
	var active atomic.Int32
	engine.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		active.Add(1)
		defer active.Add(-1)
		started <- struct{}{}
		select {
		case <-advance:
			return searchHTML(200, searchRow("/book", "星海", "清风", ""), req), nil
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		out, err := engine.SearchAll(ctx, "reader", "星海")
		if err == nil && out.Searched != searchWorkers+2 {
			err = fmt.Errorf("searched %d, wanted %d", out.Searched, searchWorkers+2)
		}
		result <- err
	}()
	for range searchWorkers {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatalf("only %d upstream searches admitted", active.Load())
		}
	}
	if active.Load() != searchWorkers {
		t.Fatalf("workers were not concurrently executing across sites: %d", active.Load())
	}
	close(advance)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestAggregateSearchSharesHitsButNotReaderTickets(t *testing.T) {
	engine := newSearchTestEngine(t)
	source := addSearchSource(t, engine.catalog, "书源", "fast.example", true)
	started := make(chan struct{})
	advance := make(chan struct{})
	var fetched atomic.Int32
	engine.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		if fetched.Add(1) == 1 {
			close(started)
		}
		select {
		case <-advance:
			return searchHTML(200, searchRow("/book", "星海", "清风", ""), req), nil
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	firstCtx, leave := context.WithCancel(ctx)
	defer leave()
	type answer struct {
		out SearchResponse
		err error
	}
	first, other := make(chan answer, 1), make(chan answer, 1)
	go func() { out, err := engine.SearchAll(firstCtx, "reader-1", "星海"); first <- answer{out, err} }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("first upstream lookup did not begin")
	}
	go func() { out, err := engine.SearchAll(ctx, "reader-2", "星海"); other <- answer{out, err} }()
	for {
		joined := false
		engine.search.hits.mu.Lock()
		for _, work := range engine.search.hits.pending {
			joined = joined || work.waiters == 2
		}
		engine.search.hits.mu.Unlock()
		if joined {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("second account did not join the active lookup")
		case <-time.After(time.Millisecond):
		}
	}
	leave()
	if got := <-first; !errors.Is(got.err, context.Canceled) {
		t.Fatalf("first account was not canceled: %v", got.err)
	}
	close(advance)
	if got := <-other; got.err != nil || len(got.out.Results) != 1 || fetched.Load() != 1 {
		t.Fatalf("leaving one account canceled the other or fetched twice: fetched=%d out=%+v error=%v", fetched.Load(), got.out, got.err)
	} else if _, err := engine.openTicket("reader-2", got.out.Results[0].Variants[0].Ticket); err != nil {
		t.Fatalf("second reader could not use result: %v", err)
	}
	later, err := engine.SearchAll(ctx, "reader-3", "星海")
	if err != nil || len(later.Results) != 1 || fetched.Load() != 1 {
		t.Fatalf("expected successful raw-hit cache reuse: fetched=%d out=%+v error=%v", fetched.Load(), later, err)
	}
	ticket := later.Results[0].Variants[0].Ticket
	if _, err := engine.openTicket("reader-3", ticket); err != nil {
		t.Fatalf("cached result was not signed for the new reader: %v", err)
	}
	if _, err := engine.openTicket("reader-2", ticket); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cached result leaked a usable ticket across readers: %v", err)
	}
	_, raw, err := engine.catalog.Get(source.ID)
	if err != nil {
		t.Fatal(err)
	}
	var rules map[string]any
	if err := json.Unmarshal(raw, &rules); err != nil {
		t.Fatal(err)
	}
	rules["ruleSearch"].(map[string]any)["intro"] = ".other-intro@text"
	modified, _ := json.Marshal(rules)
	if _, err := engine.catalog.Save(source.ID, modified); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.SearchAll(ctx, "reader-3", "星海"); err != nil || fetched.Load() != 2 {
		t.Fatalf("edited rule did not invalidate cache: fetched=%d error=%v", fetched.Load(), err)
	}
}

func BenchmarkAggregateSearchFourReaders(b *testing.B) {
	for _, budget := range []int{28, 40, 48} {
		b.Run(fmt.Sprintf("background-%d", budget), func(b *testing.B) {
			engine := newSearchTestEngine(b)
			engine.background = make(chan struct{}, budget)
			for i := range 64 {
				addSearchSource(b, engine.catalog, fmt.Sprintf("源%02d", i), fmt.Sprintf("source-%02d.example", i), true)
			}
			engine.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
				select {
				case <-time.After(15 * time.Millisecond):
					return searchHTML(200, searchRow("/book", "星海", "清风", ""), req), nil
				case <-req.Context().Done():
					return nil, req.Context().Err()
				}
			})
			for i := 0; b.Loop(); i++ {
				var wg sync.WaitGroup
				for user := range 4 {
					wg.Go(func() {
						out, err := engine.SearchAll(context.Background(), fmt.Sprintf("reader-%d", user), fmt.Sprintf("星海-%d-%d", i, user))
						if err != nil || out.Searched != 64 {
							b.Errorf("incomplete controlled search: searched=%d err=%v", out.Searched, err)
						}
					})
				}
				wg.Wait()
			}
		})
	}
}
