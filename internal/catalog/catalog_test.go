package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestUpstreamSyncPreservesLocalChangesAndFailedRuns(t *testing.T) {
	response := "[" + source("https://one.example", "上游一") + "," + source("https://two.example", "上游二") + "]"
	status := http.StatusOK
	etag := "v1"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(304)
			return
		}
		w.Header().Set("ETag", etag)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(response))
	}))
	defer server.Close()
	file := filepath.Join(t.TempDir(), "state.db")
	store, db := openTestCatalog(t, file)
	syncer := &Syncer{store: store, endpoint: server.URL, client: server.Client()}
	run, err := syncer.Run(context.Background())
	if err != nil || run.Added != 2 {
		t.Fatalf("initial run: %+v %v", run, err)
	}
	initial := store.List(Filter{}, 1, 5)
	one := store.List(Filter{Query: "one.example"}, 1, 5).Items[0]
	two := store.List(Filter{Query: "two.example"}, 1, 5).Items[0]
	if initial.Total != 2 {
		t.Fatalf("want 2 items, got %+v", initial)
	}
	if _, err = store.Save(one.ID, json.RawMessage(source(one.URL, "本地编辑"))); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TRIGGER detect_upstream_update BEFORE UPDATE ON catalog_sources
		WHEN OLD.layer = 'upstream' BEGIN SELECT RAISE(ABORT, 'unexpected upstream update'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(one.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP TRIGGER detect_upstream_update"); err != nil {
		t.Fatal(err)
	}
	if err = store.Delete(two.ID); err != nil {
		t.Fatal(err)
	}
	run, err = syncer.Run(context.Background())
	if err != nil || run.Status != "unchanged" {
		t.Fatalf("ETag run: %+v %v", run, err)
	}
	etag = "v2"
	response = "[" + source(one.URL, "新上游一") + "," + source(two.URL, "新上游二") + "," + source("https://three.example", "上游三") + "]"
	run, err = syncer.Run(context.Background())
	if err != nil || run.Updated != 2 || run.Added != 1 {
		t.Fatalf("update run: %+v %v", run, err)
	}
	etag = "v3"
	status = 500
	if _, err = syncer.Run(context.Background()); err == nil {
		t.Fatal("expected sync error")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	loaded, _ := openTestCatalog(t, file)
	page := loaded.List(Filter{}, 1, 5)
	if page.Total != 2 || page.Items[0].Name != "本地编辑" || page.Items[0].Origin != "local" || page.Items[0].Enabled {
		t.Fatalf("unexpected persisted page: %+v", page)
	}
	state := loaded.SyncState()
	if state.History[0].Status != "failed" || state.History[1].Updated != 2 || state.LastSuccess == nil {
		t.Fatalf("unexpected history: %+v", state)
	}
	_, raw, err := loaded.Get(one.ID)
	if err != nil || !strings.Contains(string(raw), "9223372036854775806") {
		t.Fatalf("unknown rule value not preserved: %s %v", raw, err)
	}
}

func TestImportAtomicityAndDuplicates(t *testing.T) {
	s, _ := openTestCatalog(t, "")
	raw := source("https://test.example", "示例")
	if _, err := s.Import([]byte("["+raw+",{}]"), false); err == nil || s.Stats().Total != 0 {
		t.Fatal("invalid import was not atomic")
	}
	run, err := s.Import([]byte("["+raw+"]"), false)
	if err != nil || run.Added != 1 {
		t.Fatalf("%+v %v", run, err)
	}
	run, err = s.Import([]byte("["+raw+"]"), false)
	if err != nil || run.Skipped != 1 {
		t.Fatalf("%+v %v", run, err)
	}
	if _, err := s.Import([]byte("["+raw+","+raw+"]"), true); err == nil {
		t.Fatal("expected duplicate import error")
	}
	if _, err := s.Save("", []byte(raw)); err != ErrConflict {
		t.Fatal("expected conflict")
	}
}

func source(url, name string) string {
	b, _ := json.Marshal(map[string]any{"bookSourceUrl": url, "bookSourceName": name, "bookSourceGroup": "阅读, 推荐", "ruleExtra": map[string]any{"count": int64(9223372036854775806)}})
	return string(b)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSetEnabledHandlesCaseConflictHTMLEscapingAndMaxSize(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.db")
	s, db := openTestCatalog(t, file)
	prefix := `{"bookSourceName":"大书源","bookSourceUrl":"https://big.example","Enabled":true,"rule":"a<b>c&d","pad":"`
	suffix := `"}`
	// Fill right up to MaxSourceBytes so any expansion crosses the ingress limit.
	payload := prefix + strings.Repeat("x", MaxSourceBytes-len(prefix)-len(suffix)) + suffix
	saved, err := s.Save("", []byte(payload))
	if err != nil {
		t.Fatalf("save max-size source: %v", err)
	}
	disabled, err := s.SetEnabled(saved.ID, false)
	if err != nil || disabled.Enabled {
		t.Fatalf("disable source: %+v %v", disabled, err)
	}
	_, raw, err := s.Get(saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "a<b>c&d") || strings.Contains(text, `\u003c`) {
		t.Fatalf("SetEnabled escaped HTML characters")
	}
	if strings.Contains(text, `"Enabled"`) || !strings.Contains(text, `"enabled":false`) {
		t.Fatalf("SetEnabled left conflicting enabled key")
	}
	// Grow past MaxSourceBytes by toggling a source that has no enabled field at all.
	prefixNoFlag := `{"bookSourceName":"满额书源","bookSourceUrl":"https://full.example","pad":"`
	fullPayload := prefixNoFlag + strings.Repeat("y", MaxSourceBytes-len(prefixNoFlag)-len(suffix)) + suffix
	full, err := s.Save("", []byte(fullPayload))
	if err != nil {
		t.Fatalf("save full source without enabled: %v", err)
	}
	if _, err := s.SetEnabled(full.ID, false); err != nil {
		t.Fatalf("disable full source over limit: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, _ := openTestCatalog(t, file)
	got, err := reopened.SetEnabled(full.ID, true)
	if err != nil || !got.Enabled {
		t.Fatalf("re-enable full source after reopen: %+v %v", got, err)
	}
}

func TestLocalSourceDeleteAndRenameDoNotHide(t *testing.T) {
	s, db := openTestCatalog(t, "")
	local, err := s.Save("", []byte(source("https://local-a.example", "本地A")))
	if err != nil {
		t.Fatal(err)
	}
	renamed, err := s.Save(local.ID, []byte(source("https://local-b.example", "本地B")))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(renamed.ID); err != nil {
		t.Fatal(err)
	}
	var hidden int
	if err := db.QueryRow("SELECT count(*) FROM catalog_hidden").Scan(&hidden); err != nil || hidden != 0 {
		t.Fatalf("pure local rename/delete polluted catalog_hidden: count=%d err=%v", hidden, err)
	}
}

func TestParseRejectsInvalidURLPorts(t *testing.T) {
	for _, bad := range []string{
		"https://example.com:",
		"https://[::1]:",
		"https://example.com:0",
		"https://example.com:65536",
	} {
		if _, err := parse([]byte(source(bad, "坏端口"))); err == nil {
			t.Fatalf("expected invalid port error for %q", bad)
		}
	}
	for _, good := range []string{
		"https://example.com:443",
		"https://[::1]",
		"https://[::1]:8080/path",
	} {
		if _, err := parse([]byte(source(good, "好端口"))); err != nil {
			t.Fatalf("unexpected error for %q: %v", good, err)
		}
	}
}

func TestListBoundsAndReturnedCopies(t *testing.T) {
	s, _ := openTestCatalog(t, "")
	saved, err := s.Save("", []byte(source("https://copy.example", "副本")))
	if err != nil {
		t.Fatal(err)
	}
	if p := s.List(Filter{}, 0, 10); p.Page != 1 || len(p.Items) != 1 || p.Total != 1 {
		t.Fatalf("page<1 normalization failed: %+v", p)
	}
	if p := s.List(Filter{}, 1, 0); p.PageSize != 0 || len(p.Items) != 0 || p.Total != 1 {
		t.Fatalf("size<=0 guard failed: %+v", p)
	}
	if p := s.List(Filter{}, math.MaxInt, 2); len(p.Items) != 0 || p.Total != 1 {
		t.Fatalf("overflow page guard failed: %+v", p)
	}
	if p := s.ListWithHealth(Filter{}, "", -2, -5); p.Page != 1 || p.PageSize != 0 || len(p.Items) != 0 || p.Total != 1 {
		t.Fatalf("ListWithHealth bounds guard failed: %+v", p)
	}
	if p := s.ListWithHealth(Filter{}, "", math.MaxInt, 3); len(p.Items) != 0 || p.Total != 1 {
		t.Fatalf("ListWithHealth overflow guard failed: %+v", p)
	}
	got, raw, err := s.Get(saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	got.Groups[0] = "tampered"
	raw[0] = 'X'
	stats := s.Stats()
	stats.Groups[0].Name = "tampered"
	exported := s.Export(Filter{})
	exported[0][0] = 'Y'
	searchItems, _ := s.SearchSources(0)
	searchItems[0].Groups[0] = "tampered"

	fresh, freshRaw, err := s.Get(saved.ID)
	if err != nil || fresh.Groups[0] != "阅读" || freshRaw[0] != '{' || s.Stats().Groups[0].Name == "tampered" {
		t.Fatalf("internal catalog state mutated through accessor: %+v %q %+v", fresh, freshRaw[:1], s.Stats())
	}
}

func TestSyncerPanicRecoveryCancellationAndErrorSanitization(t *testing.T) {
	s, _ := openTestCatalog(t, "")
	defaultSyncer := NewSyncer(s)
	tr, ok := defaultSyncer.client.Transport.(*http.Transport)
	if !ok || tr == http.DefaultTransport || tr.ResponseHeaderTimeout != 20*time.Second || tr.MaxResponseHeaderBytes != 32<<10 {
		t.Fatalf("unexpected default syncer transport configuration: %#v", defaultSyncer.client.Transport)
	}

	panicSyncer := &Syncer{
		store:    s,
		endpoint: "https://upstream.example/books.json",
		client:   &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { panic("boom") })},
	}
	func() {
		defer func() { _ = recover() }()
		_, _ = panicSyncer.Run(context.Background())
	}()
	if s.SyncState().Running {
		t.Fatal("sync remained locked after panic in fetch")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancelSyncer := &Syncer{
		store:    s,
		endpoint: "https://upstream.example/books.json",
		client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			cancel()
			return nil, r.Context().Err()
		})},
	}
	if _, err := cancelSyncer.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if state := s.SyncState(); state.Running || len(state.History) != 0 {
		t.Fatalf("canceled sync left running flag or history: %+v", state)
	}

	failSyncer := &Syncer{
		store:    s,
		endpoint: "https://upstream.example/books.json",
		client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, &url.Error{Op: "Get", URL: "https://secret:token@internal.proxy:8080", Err: errors.New("dial tcp 10.0.0.1:8080: refused")}
		})},
	}
	run, err := failSyncer.Run(context.Background())
	if err == nil || strings.Contains(run.Error, "internal.proxy") || strings.Contains(run.Error, "10.0.0.1") {
		t.Fatalf("sync error leaked transport details: run=%+v err=%v", run, err)
	}
	if long := formatSyncError(errors.New(strings.Repeat("错", 300))); utf8.RuneCountInString(long) > 220 {
		t.Fatalf("sync error was not bounded: len=%d", utf8.RuneCountInString(long))
	}

	now := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	s.mu.Lock()
	s.state.LastSuccess = &now
	s.mu.Unlock()
	state := s.SyncState()
	*state.LastSuccess = time.Time{}
	if !s.SyncState().LastSuccess.Equal(now) {
		t.Fatal("SyncState exposed mutable LastSuccess pointer")
	}
}

func TestContextWriteMethodsRespectCancellation(t *testing.T) {
	s, _ := openTestCatalog(t, "")
	raw := []byte(source("https://ctx.example", "上下文"))
	saved, err := s.Save("", raw)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.SaveContext(ctx, "", []byte(source("https://ctx2.example", "二"))); !errors.Is(err, context.Canceled) {
		t.Fatalf("SaveContext: %v", err)
	}
	if _, err := s.SetEnabledContext(ctx, saved.ID, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("SetEnabledContext: %v", err)
	}
	if err := s.DeleteContext(ctx, saved.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("DeleteContext: %v", err)
	}
	if _, err := s.ImportContext(ctx, []byte("["+source("https://ctx3.example", "三")+"]"), false); !errors.Is(err, context.Canceled) {
		t.Fatalf("ImportContext: %v", err)
	}
}
