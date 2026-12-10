package httpapi

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"light-book/internal/catalog"
	"light-book/internal/database"
	"light-book/internal/reader"
	"light-book/internal/sourcehealth"
)

// Exercise the production composition without starting scheduled work.
func newTestRouter(t *testing.T, db *sql.DB, store *catalog.Store, syncer *catalog.Syncer, accounts *reader.Store, assets fs.FS, password string) http.Handler {
	engine := reader.NewEngine(store)
	checks := sourcehealth.New(store, engine.ProbeSource)
	return NewWithSourceHealth(store, syncer, accounts, assets, password, engine, checks, openAdminTestSessions(t, db, password))
}

func openAdminTestSessions(t *testing.T, db *sql.DB, password string) *database.AdminSessions {
	t.Helper()
	sessions, err := database.OpenAdminSessions(db, password)
	if err != nil {
		t.Fatal(err)
	}
	return sessions
}

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := database.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestAccountGatingAndReaderIsolation(t *testing.T) {
	db := openTestDB(t)
	sources, err := catalog.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	accounts, err := reader.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	h := newTestRouter(t, db, sources, catalog.NewSyncer(sources), accounts, nil, "test-admin")
	call := func(method, path, content string, session *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(content))
		if content != "" {
			if strings.Contains(path, "/books/import") {
				r.Header.Set("Content-Type", "application/octet-stream")
			} else {
				r.Header.Set("Content-Type", "application/json")
			}
		}
		if session != nil {
			r.AddCookie(session)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	expect := func(got *httptest.ResponseRecorder, status int) {
		t.Helper()
		if got.Code != status {
			t.Fatalf("status %d, want %d: %s", got.Code, status, got.Body.String())
		}
	}
	second := `{"username":"second","password":"微光留在纸页之间"}`
	first := `{"username":"first","password":"quietone"}`
	expect(call("POST", "/api/v1/auth/register", first, nil), 404)
	expect(call("POST", "/api/v1/admin/accounts", first, nil), 401)
	expect(call("GET", "/api/v1/reader/books", "", nil), 401)
	expect(call("GET", "/api/v1/reader/search?q=book", "", nil), 401)
	admin := call("POST", "/api/v1/admin/login", `{"password":"test-admin"}`, nil)
	expect(admin, 200)
	adminCookie := admin.Result().Cookies()[0]
	expect(call("GET", "/api/v1/auth/session", "", adminCookie), 401)
	expect(call("POST", "/api/v1/admin/accounts", first, adminCookie), 201)
	expect(call("POST", "/api/v1/admin/accounts", second, adminCookie), 201)
	a := call("POST", "/api/v1/auth/login", first, nil)
	b := call("POST", "/api/v1/auth/login", second, nil)
	expect(a, 200)
	expect(b, 200)
	ac, bc := a.Result().Cookies()[0], b.Result().Cookies()[0]
	expect(call("GET", "/api/v1/admin/accounts", "", ac), 401)
	expect(call("GET", "/api/v1/reader/search", "", ac), 400)
	search := call("GET", "/api/v1/reader/search?q=book", "", ac)
	expect(search, 200)
	var grouped reader.SearchResponse
	if err := json.Unmarshal(search.Body.Bytes(), &grouped); err != nil || grouped.Results == nil || grouped.Available != 0 {
		t.Fatalf("unexpected aggregate search response: %s (%v)", search.Body.String(), err)
	}
	expect(call("GET", "/api/v1/reader/search?source=missing&q=book", "", ac), 404)
	available := call("GET", "/api/v1/reader/sources", "", ac)
	expect(available, 200)
	if strings.TrimSpace(available.Body.String()) != "[]" {
		t.Fatalf("unexpected available sources: %s", available.Body.String())
	}
	stream := call("GET", "/api/v1/reader/search/stream?q=book", "", ac)
	expect(stream, 200)
	if stream.Header().Get("Content-Type") != "application/x-ndjson; charset=utf-8" ||
		stream.Header().Get("X-Accel-Buffering") != "no" || !stream.Flushed {
		t.Fatalf("search stream missing streaming headers or flush: %+v", stream.Result())
	}
	var update reader.SearchUpdate
	if err := json.Unmarshal(stream.Body.Bytes(), &update); err != nil || !update.Complete || update.Results == nil {
		t.Fatalf("unexpected search stream: %s (%v)", stream.Body.String(), err)
	}
	if !ac.HttpOnly || ac.SameSite != http.SameSiteStrictMode || ac.MaxAge < 1 {
		t.Fatalf("weak session cookie: %+v", ac)
	}
	badImportReq := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1/reader/books/import?filename=book.txt", strings.NewReader("body"))
	badImportReq.Header.Set("Content-Type", "application/octet-stream; invalid")
	badImportReq.AddCookie(ac)
	badImportRes := httptest.NewRecorder()
	h.ServeHTTP(badImportRes, badImportReq)
	expect(badImportRes, http.StatusUnsupportedMediaType)
	imported := call("POST", "/api/v1/reader/books/import?filename=book.txt", "第一章 夜读\n一页微光。\n\n第二章 清早\n窗外有鸟鸣。", ac)
	expect(imported, 201)
	var shelf reader.ShelfItem
	if err := json.Unmarshal(imported.Body.Bytes(), &shelf); err != nil || shelf.Chapters != 2 {
		t.Fatalf("%+v %v", shelf, err)
	}
	base := "/api/v1/reader/books/" + shelf.ID
	expect(call("GET", base, "", bc), 404)
	expect(call("GET", base+"/sources", "", bc), 404)
	expect(call("GET", base+"/sources", "", ac), 200)
	expect(call("GET", base+"/sources/stream", "", nil), 401)
	expect(call("GET", base+"/sources/stream?refresh=1", "", bc), 404)
	for _, headPath := range []string{
		"/api/v1/reader/search?q=book",
		"/api/v1/reader/search/stream?q=book",
		base + "/sources",
		base + "/sources/stream",
		"/api/v1/reader/covers/ticket",
		base + "/cover",
	} {
		headRes := call(http.MethodHead, headPath, "", ac)
		expect(headRes, http.StatusMethodNotAllowed)
		if headRes.Header().Get("Allow") != http.MethodGet {
			t.Fatalf("HEAD %s Allow = %q, want GET", headPath, headRes.Header().Get("Allow"))
		}
	}
	expect(call(http.MethodPost, base+"/sources/stream?refresh=1", "", ac), http.StatusOK)
	expect(call(http.MethodPost, base+"/sources/refresh", "", ac), http.StatusOK)
	crossRefresh := httptest.NewRequest(http.MethodPost, "http://localhost"+base+"/sources/stream?refresh=1", nil)
	crossRefresh.Header.Set("Origin", "https://other.example")
	crossRefresh.AddCookie(ac)
	crossRefreshRes := httptest.NewRecorder()
	h.ServeHTTP(crossRefreshRes, crossRefresh)
	expect(crossRefreshRes, http.StatusForbidden)
	choices := call("GET", base+"/sources/stream", "", ac)
	expect(choices, 200)
	var choicesUpdate reader.BookSourceUpdate
	if err := json.Unmarshal(choices.Body.Bytes(), &choicesUpdate); err != nil || !choicesUpdate.Complete || !choices.Flushed ||
		choices.Header().Get("Content-Type") != "application/x-ndjson; charset=utf-8" || choices.Header().Get("X-Accel-Buffering") != "no" {
		t.Fatalf("unexpected sources stream: %s (%v)", choices.Body.String(), err)
	}
	expect(call("GET", base+"/chapters/1?sourceRevision=1", "", ac), 409)
	expect(call("PUT", base+"/progress", `{"chapter":1,"position":0.4}`, ac), 200)
	expect(call("PUT", base+"/progress", `{"chapter":1,"position":0.5,"readAt":"2025-02-01T10:00:00Z"}`, ac), 200)
	// A failed local acknowledgement must not let a stale checkpoint undo a newer save.
	replay := call("PUT", base+"/progress", `{"chapter":0,"position":0,"readAt":"2025-02-01T08:00:00Z","onlyIfNewer":true}`, ac)
	expect(replay, 200)
	var detail reader.ShelfItem
	if err := json.Unmarshal(replay.Body.Bytes(), &detail); err != nil || detail.Progress.Chapter != 1 || detail.Progress.Position != 0.5 {
		t.Fatalf("older replay displaced a newer save: %s (%v)", replay.Body.String(), err)
	}
	undated := call("PUT", base+"/progress", `{"chapter":0,"position":0,"onlyIfNewer":true}`, ac)
	expect(undated, 200)
	if err := json.Unmarshal(undated.Body.Bytes(), &detail); err != nil || detail.Progress.Chapter != 1 || detail.Progress.Position != 0.5 {
		t.Fatalf("undated replay displaced a dated save: %s (%v)", undated.Body.String(), err)
	}
	ch := call("GET", base+"/chapters/1", "", ac)
	expect(ch, 200)
	if !bytes.Contains(ch.Body.Bytes(), []byte("窗外有鸟鸣。")) {
		t.Fatal(ch.Body.String())
	}
	batch := call("GET", base+"/offline?from=1&count=8", "", ac)
	expect(batch, 200)
	var offline struct {
		Chapters []struct {
			Index int
			Text  string
		}
	}
	if err := json.Unmarshal(batch.Body.Bytes(), &offline); err != nil || len(offline.Chapters) != 1 || offline.Chapters[0].Index != 1 || offline.Chapters[0].Text != "窗外有鸟鸣。" {
		t.Fatalf("unexpected offline batch: %s, %v", batch.Body.String(), err)
	}
	expect(call("GET", base+"/offline?count=9", "", ac), 400)
	expect(call("GET", base+"/offline?from=-1", "", ac), 400)
	expect(call("GET", base+"/offline?from=2", "", ac), 404)
	expect(call("GET", base+"/offline", "", bc), 404)
	expect(call("GET", base+"/offline", "", nil), 401)
	expect(call("PATCH", "/api/v1/admin/accounts/first", `{"enabled":false}`, adminCookie), 200)
	expect(call("GET", base, "", ac), 401)
	expect(call("GET", "/api/v1/reader/books", "", bc), 200)
}

func TestServingPWAShellAndOrigin(t *testing.T) {
	db := openTestDB(t)
	store, err := catalog.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	assets := fstest.MapFS{
		"index.html":                      {Data: []byte("shell proof")},
		"sw.js":                           {Data: []byte("worker proof")},
		"favicon.ico":                     {Data: []byte("icon proof")},
		"icon-apple-touch.png":            {Data: []byte("touch icon proof")},
		"manifest.webmanifest":            {Data: []byte(`{"id":"/"}`)},
		"assets/app-123.js":               {Data: []byte("asset proof")},
		"assets/.hidden.js":               {Data: []byte("secret")},
		"assets/sub":                      {Mode: fs.ModeDir | 0755},
		"licenses/legado-clean-rules.txt": {Data: []byte("license proof")},
		"licenses/.secret.txt":            {Data: []byte("hidden license")},
	}
	h := newTestRouter(t, db, store, catalog.NewSyncer(store), nil, assets, "")
	for _, path := range []string{"/", "/index.html", "/admin", "/book/test", "/read/test", "/sw.js", "/favicon.ico", "/icon-apple-touch.png",
		"/manifest.webmanifest", "/assets/app-123.js", "/licenses/legado-clean-rules.txt"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost"+path, nil))
		if w.Code != 200 {
			t.Fatalf("%s returned %d", path, w.Code)
		}
		if path == "/favicon.ico" && (w.Header().Get("Content-Type") != "image/x-icon" ||
			w.Header().Get("Cache-Control") != "no-cache" || w.Body.String() != "icon proof") {
			t.Fatalf("favicon was not served as a revalidatable icon: %+v", w.Result())
		}
		if path == "/manifest.webmanifest" && (w.Header().Get("Content-Type") != "application/manifest+json" ||
			w.Header().Get("Cache-Control") != "no-cache") {
			t.Fatalf("manifest was not served as a revalidatable manifest: %+v", w.Result())
		}
		if path == "/assets/app-123.js" && w.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
			t.Fatalf("hashed asset was not served as immutable: %+v", w.Result())
		}
	}
	for _, blocked := range []string{"/assets/.hidden.js", "/assets/sub", "/assets/missing.js", "/licenses/.secret.txt", "/licenses/missing.txt"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost"+blocked, nil))
		if w.Code != http.StatusNotFound || w.Header().Get("Cache-Control") != "" {
			t.Fatalf("%s returned %d with Cache-Control %q", blocked, w.Code, w.Header().Get("Cache-Control"))
		}
	}
	adminSlash := httptest.NewRecorder()
	h.ServeHTTP(adminSlash, httptest.NewRequest("GET", "http://localhost/admin/?tab=sources", nil))
	if adminSlash.Code != http.StatusFound || adminSlash.Header().Get("Location") != "../admin?tab=sources" {
		t.Fatalf("/admin/ returned %d Location=%q", adminSlash.Code, adminSlash.Header().Get("Location"))
	}
	for _, host := range []string{"localhost", "rebinding.example"} {
		r := httptest.NewRequest("POST", "http://"+host+"/api/v1/admin/sources", nil)
		r.Header.Set("Origin", "https://other.example")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("%s returned %d", host, w.Code)
		}
	}
}

func TestSourcesStreamRefreshLocksSearchAndCountLanes(t *testing.T) {
	db := openTestDB(t)
	sources, err := catalog.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	accounts, err := reader.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	u, err := accounts.CreateAccount("laneuser", "Lane", "quietone")
	if err != nil {
		t.Fatal(err)
	}
	_, token, _, err := accounts.LoginReplacing(t.Context(), "laneuser", "quietone", "")
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: sessionCookie, Value: token}
	a := &API{store: sources, reader: accounts, activeReaderTasks: make(map[string]struct{})}
	mux := http.NewServeMux()
	a.registerReaderSources(mux, accounts, reader.NewEngine(sources))

	for _, busyLane := range []string{u.ID, "source-counts:" + u.ID} {
		a.activeReaderTasks[busyLane] = struct{}{}
		r := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1/reader/books/missing/sources/stream?refresh=1", nil)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusTooManyRequests {
			t.Fatalf("busy lane %q returned %d, want 429", busyLane, w.Code)
		}
		delete(a.activeReaderTasks, busyLane)
		if len(a.activeReaderTasks) != 0 {
			t.Fatalf("leaked active reader tasks after busy lane %q: %v", busyLane, a.activeReaderTasks)
		}
	}
}
