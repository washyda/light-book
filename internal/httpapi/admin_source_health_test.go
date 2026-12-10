package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"light-book/internal/catalog"
	"light-book/internal/reader"
	"light-book/internal/sourcehealth"
)

func TestAdminSourceHealthAuthorizationFilteringAndRawExport(t *testing.T) {
	db := openTestDB(t)
	store, err := catalog.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	add := func(name string) catalog.Source {
		t.Helper()
		item, err := store.Save("", []byte(`{"bookSourceName":"`+name+`","bookSourceUrl":"https://`+name+`.example.org","enabled":true}`))
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	healthy := add("healthy")
	_ = add("unobserved")
	checks := sourcehealth.New(store, func(context.Context, catalog.SourceHealthTarget) catalog.HealthObservation {
		return catalog.HealthObservation{Outcome: catalog.HealthReadable, Reason: "已读取正文"}
	})
	h := NewWithSourceHealth(store, catalog.NewSyncer(store), nil, nil, "test-admin", reader.NewEngine(store), checks, openAdminTestSessions(t, db, "test-admin"))

	check := func(method, path, input string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(input))
		if input != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s got status %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}

	const root = "/api/v1/admin"
	manual := root + "/sources/" + healthy.ID + "/health/check"
	check("GET", root+"/sources", "", nil, 401)
	check("GET", root+"/source-health", "", nil, 401)
	check("GET", root+"/sources/export?health=healthy", "", nil, 401)
	check("POST", manual, "", nil, 401)

	admin := check("POST", root+"/login", `{"password":"test-admin"}`, nil, 200).Result().Cookies()[0]
	check("GET", root+"/sources?health=invalid", "", admin, 400)
	check("POST", root+"/sources/missing/health/check", "", admin, 404)
	checked := check("POST", manual, "", admin, 200)
	var health catalog.SourceHealth
	if err := json.Unmarshal(checked.Body.Bytes(), &health); err != nil || health.State != catalog.HealthHealthy || health.CheckedAt == nil {
		t.Fatalf("unexpected check response: %s (%v)", checked.Body, err)
	}
	if retry := check("POST", manual, "", admin, 429).Header().Get("Retry-After"); retry == "" {
		t.Fatal("cooldown has no Retry-After")
	}

	filtered := check("GET", root+"/sources?health=healthy", "", admin, 200)
	var result struct {
		Items []struct {
			catalog.Source
			Health catalog.SourceHealth
		}
		Total int
	}
	if err := json.Unmarshal(filtered.Body.Bytes(), &result); err != nil || result.Total != 1 ||
		len(result.Items) != 1 || result.Items[0].ID != healthy.ID || !result.Items[0].Enabled {
		t.Fatalf("unexpected filtered admin results: %s (%v)", filtered.Body, err)
	}

	raw := check("GET", root+"/sources/export?health=healthy&download=true", "", admin, 200)
	if !strings.Contains(raw.Header().Get("Content-Disposition"), "attachment") || strings.Contains(raw.Body.String(), "unobserved") ||
		strings.Contains(raw.Body.String(), "failureCount") || !strings.Contains(raw.Body.String(), "bookSourceUrl") {
		t.Fatalf("export is not clean and scoped: %s", raw.Body)
	}
	stats := check("GET", root+"/source-health", "", admin, 200)
	var status struct {
		IntervalSeconds int
		Counts          map[catalog.HealthState]int
	}
	if err := json.Unmarshal(stats.Body.Bytes(), &status); err != nil || status.Counts[catalog.HealthHealthy] != 1 ||
		status.Counts[catalog.HealthUnchecked] != 1 || status.IntervalSeconds != 86400 {
		t.Fatalf("bad scheduler status: %s (%v)", stats.Body, err)
	}

	check("GET", "/api/v1/sources", "", nil, http.StatusUnauthorized)
	compat := check("GET", "/api/v1/sources", "", admin, http.StatusOK)
	if strings.Contains(compat.Body.String(), `"health"`) || strings.Contains(compat.Body.String(), "checkedAt") {
		t.Fatalf("operational observations leaked into the compatibility catalogue: %s", compat.Body)
	}
}

func TestSourceHealthEndpointsOmittedWithoutMonitor(t *testing.T) {
	db := openTestDB(t)
	store, err := catalog.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	h := NewWithSourceHealth(store, catalog.NewSyncer(store), nil, nil, "test-admin", nil, nil, openAdminTestSessions(t, db, "test-admin"))
	login := adminTestRequest(h, http.MethodPost, "/api/v1/admin/login", `{"password":"test-admin"}`, nil, nil)
	adminTestExpect(t, login, http.StatusOK)
	cookie := login.Result().Cookies()[0]
	adminTestExpect(t, adminTestRequest(h, http.MethodGet, "/api/v1/admin/sources", "", cookie, nil), http.StatusOK)
	adminTestExpect(t, adminTestRequest(h, http.MethodGet, "/api/v1/admin/sources/export", "", cookie, nil), http.StatusOK)
	adminTestExpect(t, adminTestRequest(h, http.MethodGet, "/api/v1/admin/source-health", "", cookie, nil), http.StatusNotFound)
	adminTestExpect(t, adminTestRequest(h, http.MethodPost, "/api/v1/admin/sources/any/health/check", "", cookie, nil), http.StatusNotFound)
}
