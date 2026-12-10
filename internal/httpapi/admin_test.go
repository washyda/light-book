package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"light-book/internal/database"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"light-book/internal/catalog"
)

const adminTestPassword = "a-long-admin-password"
const adminTestLogin = "{\"password\":\"" + adminTestPassword + "\"}"

func adminTestHandler(t *testing.T, password string) http.Handler {
	t.Helper()
	db := openTestDB(t)
	store, err := catalog.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	return newTestRouter(t, db, store, catalog.NewSyncer(store), nil, nil, password)
}

func adminTestRequest(h http.Handler, method, route, body string, cookie *http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://localhost"+route, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	for name, value := range headers {
		r.Header.Set(name, value)
	}
	response := httptest.NewRecorder()
	h.ServeHTTP(response, r)
	return response
}

func adminTestExpect(t *testing.T, resp *httptest.ResponseRecorder, status int) {
	t.Helper()
	if resp.Code != status {
		t.Fatalf("status %d, want %d: %s", resp.Code, status, resp.Body.String())
	}
}

func TestAdminPasswordSession(t *testing.T) {
	t.Parallel()
	h := adminTestHandler(t, adminTestPassword)
	session := func(cookie *http.Cookie) *httptest.ResponseRecorder {
		return adminTestRequest(h, "GET", "/api/v1/admin/session", "", cookie, nil)
	}
	login := func(body string, cookie *http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
		return adminTestRequest(h, "POST", "/api/v1/admin/login", body, cookie, headers)
	}
	logout := func(cookie *http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
		return adminTestRequest(h, "POST", "/api/v1/admin/logout", "", cookie, headers)
	}
	crossOrigin := map[string]string{"Origin": "https://other.example"}

	adminTestExpect(t, session(nil), http.StatusUnauthorized)
	adminTestExpect(t, adminTestRequest(h, "GET", "/api/v1/admin/session", "", nil, map[string]string{
		"Authorization": "Bearer " + adminTestPassword,
	}), http.StatusUnauthorized)
	adminTestExpect(t, login(adminTestLogin, nil, crossOrigin), http.StatusForbidden)
	wrong := login("{\"password\":\"wrong\"}", nil, nil)
	adminTestExpect(t, wrong, http.StatusUnauthorized)
	if got := wrong.Result().Cookies(); len(got) != 0 {
		t.Fatal("invalid password issued a cookie")
	}

	ok := login(adminTestLogin, nil, map[string]string{"Origin": "http://localhost"})
	adminTestExpect(t, ok, http.StatusOK)
	if ok.Header().Get("Cache-Control") != "no-store" || strings.Contains(ok.Body.String(), adminTestPassword) {
		t.Fatal("login response must not be cached or disclose the password")
	}
	cookies := ok.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("expected one admin session cookie")
	}
	cookie := cookies[0]
	if cookie.Name != adminSessionCookie || cookie.Path != "/api/v1" || cookie.Domain != "" ||
		!cookie.HttpOnly || cookie.Secure || cookie.SameSite != http.SameSiteStrictMode ||
		cookie.MaxAge != int(adminSessionTTL/time.Second) || !cookie.Expires.After(time.Now()) ||
		cookie.Value == "" || cookie.Value == adminTestPassword {
		t.Fatal("invalid admin cookie attributes")
	}
	adminTestExpect(t, session(cookie), http.StatusOK)
	adminTestExpect(t, adminTestRequest(h, "GET", "/api/v1/sources", "", cookie, nil), http.StatusOK)
	adminTestExpect(t, adminTestRequest(h, "POST", "/api/v1/admin/sources",
		"{\"bookSourceUrl\":\"https://example.org\",\"bookSourceName\":\"Test source\"}", cookie, crossOrigin), http.StatusForbidden)
	adminTestExpect(t, logout(cookie, crossOrigin), http.StatusForbidden)
	adminTestExpect(t, session(cookie), http.StatusOK)

	rotated := login(adminTestLogin, cookie, nil)
	adminTestExpect(t, rotated, http.StatusOK)
	adminTestExpect(t, session(cookie), http.StatusUnauthorized)
	if got := rotated.Result().Cookies(); len(got) != 1 || got[0].Value == cookie.Value {
		t.Fatal("logging in again did not rotate the session")
	} else {
		cookie = got[0]
	}
	adminTestExpect(t, session(cookie), http.StatusOK)

	out := logout(cookie, nil)
	adminTestExpect(t, out, http.StatusNoContent)
	cookies = out.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != adminSessionCookie ||
		cookies[0].Path != adminSessionPath || cookies[0].MaxAge >= 0 || cookies[0].Value != "" {
		t.Fatal("logout did not clear the admin cookie")
	}
	adminTestExpect(t, session(cookie), http.StatusUnauthorized)
	adminTestExpect(t, logout(nil, nil), http.StatusNoContent)
}

func TestAdminLoginRateLimit(t *testing.T) {
	t.Parallel()
	h := adminTestHandler(t, adminTestPassword)
	for i := 0; i < 12; i++ {
		resp := adminTestRequest(h, "POST", "/api/v1/admin/login", "{\"password\":\"wrong\"}", nil, nil)
		adminTestExpect(t, resp, http.StatusUnauthorized)
	}
	resp := adminTestRequest(h, "POST", "/api/v1/admin/login", adminTestLogin, nil, nil)
	adminTestExpect(t, resp, http.StatusTooManyRequests)
	if resp.Header().Get("Retry-After") == "" {
		t.Fatal("rate limited response missing Retry-After")
	}
}

func TestAdminPasswordMissing(t *testing.T) {
	t.Parallel()
	h := adminTestHandler(t, "")
	adminTestExpect(t, adminTestRequest(h, "GET", "/api/v1/admin/session", "", nil, nil), http.StatusServiceUnavailable)
	adminTestExpect(t, adminTestRequest(h, "POST", "/api/v1/admin/login", adminTestLogin, nil, nil), http.StatusServiceUnavailable)
	adminTestExpect(t, adminTestRequest(h, "POST", "/api/v1/admin/sources", "{}", nil, nil), http.StatusServiceUnavailable)
	adminTestExpect(t, adminTestRequest(h, "GET", "/api/v1/sources", "", nil, nil), http.StatusServiceUnavailable)

	config := adminTestRequest(h, "GET", "/api/v1/config", "", nil, nil)
	adminTestExpect(t, config, http.StatusOK)
	var flags map[string]bool
	if err := json.Unmarshal(config.Body.Bytes(), &flags); err != nil || !flags["adminAuthRequired"] || flags["adminPasswordConfigured"] {
		t.Fatal("public config did not reflect disabled admin access")
	}
}

func TestAdminSessionSurvivesRestartAndIsRevokedByPasswordRotation(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "lightbook.db")
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	store, err := catalog.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	h := newTestRouter(t, db, store, catalog.NewSyncer(store), nil, nil, adminTestPassword)
	login := adminTestRequest(h, "POST", "/api/v1/admin/login", adminTestLogin, nil, nil)
	adminTestExpect(t, login, http.StatusOK)
	cookie := login.Result().Cookies()[0]
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	store, err = catalog.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	sessions := openAdminTestSessions(t, db, adminTestPassword)
	hash := sha256.Sum256([]byte(cookie.Value))
	if valid, err := sessions.Valid(context.Background(), hash, cookie.Expires.Add(time.Second)); valid || err != nil {
		t.Fatalf("expired management session valid=%v, error=%v", valid, err)
	}
	h = newTestRouter(t, db, store, catalog.NewSyncer(store), nil, nil, adminTestPassword)
	adminTestExpect(t, adminTestRequest(h, "GET", "/api/v1/admin/session", "", cookie, nil), http.StatusOK)
	_ = openAdminTestSessions(t, db, "changed-admin-password")
	h = newTestRouter(t, db, store, catalog.NewSyncer(store), nil, nil, adminTestPassword)
	adminTestExpect(t, adminTestRequest(h, "GET", "/api/v1/admin/session", "", cookie, nil), http.StatusUnauthorized)
}

func TestImportSourcesValidatesMediaTypeBeforeTakingSlot(t *testing.T) {
	a := &API{sourceImport: make(chan struct{}, 1)}
	a.sourceImport <- struct{}{}
	r := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1/admin/import", strings.NewReader("[]"))
	r.Header.Set("Content-Type", "application/json; broken")
	w := httptest.NewRecorder()
	a.importSources(w, r)
	adminTestExpect(t, w, http.StatusUnsupportedMediaType)
}
