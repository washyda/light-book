package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

var testTrustedProxy = netip.MustParsePrefix("10.55.0.0/28")

func TestTransportOnlyTrustsConfiguredProxy(t *testing.T) {
	for _, tc := range []struct {
		name, peer, url      string
		proto, forwarded     []string
		wantHTTPS, wantPlain bool
		wantIP               string
	}{
		{name: "direct HTTPS", peer: "192.0.2.3:8421", url: "https://library.example", wantHTTPS: true, wantIP: "192.0.2.3"},
		{name: "direct HTTP", peer: "192.0.2.4:8421", url: "http://library.example", proto: []string{"https"}, forwarded: []string{"198.51.100.8"}, wantIP: "192.0.2.4"},
		{name: "trusted edge", peer: "10.55.0.2:8421", url: "http://library.example", proto: []string{"https"}, forwarded: []string{"198.51.100.5, 192.0.2.3, 10.55.0.3"}, wantHTTPS: true, wantIP: "192.0.2.3"},
		{name: "ambiguous protocol", peer: "10.55.0.2:8421", url: "http://library.example", proto: []string{"http", "https"}, wantPlain: true, wantIP: "10.55.0.2"},
		{name: "ambiguous forwarding chain", peer: "10.55.0.2:8421", url: "http://library.example", proto: []string{"http,https"}, forwarded: []string{"192.0.2.3, invalid-hop"}, wantPlain: true, wantIP: "10.55.0.2"},
		{name: "outer hop HTTP", peer: "10.55.0.2:8421", url: "https://library.example", proto: []string{"http"}, forwarded: []string{"2001:db8::1", "10.55.0.3"}, wantPlain: true, wantIP: "2001:db8::1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := TrustedProxyMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := RequestHTTPS(r); got != tc.wantHTTPS {
					t.Fatalf("HTTPS: got %t want %t", got, tc.wantHTTPS)
				}
				if got := RequestForwardedPlainHTTP(r); got != tc.wantPlain {
					t.Fatalf("forwardedPlainHTTP: got %t want %t", got, tc.wantPlain)
				}
				if got := RequestClientIP(r).String(); got != tc.wantIP {
					t.Fatalf("address: got %q want %q", got, tc.wantIP)
				}
			}), []netip.Prefix{testTrustedProxy})
			r := httptest.NewRequest(http.MethodGet, tc.url, nil)
			r.RemoteAddr = tc.peer
			for _, value := range tc.proto {
				r.Header.Add("X-Forwarded-Proto", value)
			}
			for _, value := range tc.forwarded {
				r.Header.Add("X-Forwarded-For", value)
			}
			h.ServeHTTP(httptest.NewRecorder(), r)
		})
	}
}

func TestOriginGuardChecksExactOriginForPrivateRequests(t *testing.T) {
	for _, tc := range []struct {
		name, method, site string
		origins            []string
		allowed            bool
	}{
		{name: "same-origin browser", method: http.MethodPost, origins: []string{"https://Library.example:443"}, site: "same-origin", allowed: true},
		{name: "client without browser metadata", method: http.MethodPost, allowed: true},
		{name: "direct navigation", method: http.MethodGet, site: "none", allowed: true},
		{name: "other scheme", method: http.MethodPost, origins: []string{"http://library.example"}},
		{name: "other port", method: http.MethodPost, origins: []string{"https://library.example:8443"}},
		{name: "non-serialized origin", method: http.MethodPost, origins: []string{"https://library.example/?a=1"}},
		{name: "opaque origin", method: http.MethodPost, origins: []string{"null"}},
		{name: "multiple origins", method: http.MethodPost, origins: []string{"https://library.example", "https://other.example"}},
		{name: "same-site origin distinction", method: http.MethodGet, site: "same-site"},
		{name: "other site navigation", method: http.MethodGet, site: "cross-site"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, "https://library.example/api/v1/auth/session", nil)
			for _, value := range tc.origins {
				r.Header.Add("Origin", value)
			}
			if tc.site != "" {
				r.Header.Set("Sec-Fetch-Site", tc.site)
			}
			w := httptest.NewRecorder()
			if got := checkOrigin(w, r); got != tc.allowed || (!got && w.Code != http.StatusForbidden) {
				t.Fatalf("allowed=%t status=%d", got, w.Code)
			}
		})
	}
}

func TestHTTPSCookieAndJSONRequestProtection(t *testing.T) {
	app := TrustedProxyMiddleware(adminTestHandler(t, adminTestPassword), []netip.Prefix{testTrustedProxy})
	const path = "/api/v1/admin/login"
	serve := func(typ, origin, peer string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://library.example"+path, strings.NewReader(adminTestLogin))
		r.RemoteAddr = peer
		r.Header.Set("Content-Type", typ)
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		return w
	}
	adminTestExpect(t, serve("application/json", "https://library.example", "192.0.2.8:8888"), http.StatusForbidden)
	adminTestExpect(t, serve("text/plain", "https://library.example", "10.55.0.2:8888"), http.StatusUnsupportedMediaType)
	w := serve("application/json; charset=utf-8", "https://library.example", "10.55.0.2:8888")
	adminTestExpect(t, w, http.StatusOK)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("expected one cookie")
	}
	c := cookies[0]
	if c.Name != "__Host-"+adminSessionCookie || !c.Secure || !c.HttpOnly || c.Path != "/" || c.Domain != "" || c.SameSite != http.SameSiteStrictMode {
		t.Fatalf("weak HTTPS admin cookie: %+v", c)
	}
	r := httptest.NewRequest(http.MethodGet, "https://library.example/api/v1/admin/session", nil)
	r.AddCookie(c)
	w = httptest.NewRecorder()
	app.ServeHTTP(w, r)
	adminTestExpect(t, w, http.StatusOK)

	set := httptest.NewRecorder()
	setSession(set, r, strings.Repeat("a", 64), time.Now().Add(time.Hour))
	s := set.Result().Cookies()[0]
	if s.Name != "__Host-"+sessionCookie || !s.Secure || !s.HttpOnly || s.Path != "/" || s.Domain != "" || s.SameSite != http.SameSiteStrictMode {
		t.Fatalf("weak HTTPS reader cookie: %+v", s)
	}
	r.AddCookie(s)
	if readReaderSession(r) != s.Value {
		t.Fatal("HTTPS reader cookie cannot be read")
	}
	plain := httptest.NewRequest(http.MethodGet, "http://library.example/api/v1/auth/session", nil)
	plain.AddCookie(s)
	if readReaderSession(plain) != "" {
		t.Fatal("plain HTTP accepted the HTTPS reader cookie")
	}
}

func TestLoginGuardBoundsClientNetworkAndSharedAttempts(t *testing.T) {
	g := newLoginGuard(2, 3, time.Minute)
	take := func(addr string) (bool, time.Duration) {
		r := httptest.NewRequest(http.MethodPost, "http://library.example/api/v1/auth/login", nil)
		r.RemoteAddr = addr
		release, retry := g.take(r)
		if release != nil {
			release()
			return true, retry
		}
		return false, retry
	}
	for _, addr := range []string{"[2001:db8:1::1]:9876", "[2001:db8:1::2]:9876", "[2001:db8:2::1]:9876"} {
		if ok, _ := take(addr); !ok {
			t.Fatalf("under quota refused: %s", addr)
		}
		if strings.Contains(addr, "::2") {
			if ok, retry := take("[2001:db8:1::3]:9876"); ok || retry <= 0 {
				t.Fatal("same IPv6 network did not share the budget")
			}
		}
	}
	if ok, retry := take("192.0.2.33:9876"); ok || retry <= 0 {
		t.Fatal("a different network exceeded the shared quota")
	}
}

func TestForwardedClientIPScansOnlyAuthoritativeSuffix(t *testing.T) {
	trusted := []netip.Prefix{testTrustedProxy}
	manyHeaders := make([]string, 0, 12)
	for i := 0; i < 11; i++ {
		manyHeaders = append(manyHeaders, "203.0.113.1")
	}
	manyHeaders = append(manyHeaders, "198.51.100.9, 10.55.0.3")
	if got := forwardedClientIP(manyHeaders, trusted).String(); got != "198.51.100.9" {
		t.Fatalf("many headers got %q, want 198.51.100.9", got)
	}
	longPrefix := []string{strings.Repeat("garbage,", 400) + " 198.51.100.11, 10.55.0.3"}
	if got := forwardedClientIP(longPrefix, trusted).String(); got != "198.51.100.11" {
		t.Fatalf("long prefix got %q, want 198.51.100.11", got)
	}
	oversizedHop := []string{"198.51.100.11, " + strings.Repeat(" ", 2048) + "10.55.0.3"}
	if got := forwardedClientIP(oversizedHop, trusted); got.IsValid() {
		t.Fatalf("oversized hop unexpectedly yielded %q", got)
	}
	tooManyHops := []string{strings.Repeat("10.55.0.3,", 16) + "198.51.100.12"}
	if got := forwardedClientIP(tooManyHops, trusted).String(); got != "198.51.100.12" {
		t.Fatalf("rightmost untrusted hop got %q, want 198.51.100.12", got)
	}
	tooManyTrusted := []string{"198.51.100.12" + strings.Repeat(",10.55.0.3", 16)}
	if got := forwardedClientIP(tooManyTrusted, trusted); got.IsValid() {
		t.Fatalf("too many trusted hops unexpectedly yielded %q", got)
	}
	withPort := []string{"198.51.100.15:43210, 10.55.0.3:8080"}
	if got := forwardedClientIP(withPort, trusted).String(); got != "198.51.100.15" {
		t.Fatalf("host:port hop got %q, want 198.51.100.15", got)
	}
}

func TestLoginGuardDirectLoopbackBypassesSharedQuota(t *testing.T) {
	g := newLoginGuard(2, 2, time.Minute)
	loopbackProxy := []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}
	attempt := func(peer string, proto, forwarded string) bool {
		allowed := false
		h := TrustedProxyMiddleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			if release, _ := g.take(r); release != nil {
				release()
				allowed = true
			}
		}), loopbackProxy)
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:28823/api/v1/admin/login", nil)
		r.RemoteAddr = peer
		if proto != "" {
			r.Header.Set("X-Forwarded-Proto", proto)
		}
		if forwarded != "" {
			r.Header.Set("X-Forwarded-For", forwarded)
		}
		h.ServeHTTP(httptest.NewRecorder(), r)
		return allowed
	}

	if !attempt("127.0.0.1:50001", "", "") {
		t.Fatal("first direct loopback login refused")
	}
	// Direct loopback must not consume external shared budget (global=2).
	if !attempt("198.51.100.1:50001", "", "") || !attempt("198.51.100.2:50001", "", "") {
		t.Fatal("external attempts should still have full shared budget")
	}
	if attempt("198.51.100.3:50001", "", "") {
		t.Fatal("external shared quota should be exhausted")
	}
	// Proxied traffic from loopback peer must still obey shared quota.
	if attempt("127.0.0.1:50002", "https", "198.51.100.4") || attempt("127.0.0.1:50003", "https", "") {
		t.Fatal("forwarded request from loopback peer bypassed shared quota")
	}
	// Direct loopback retains its own per-IP allowance.
	if !attempt("127.0.0.1:50004", "", "") {
		t.Fatal("second direct loopback login blocked by external shared quota")
	}
	if attempt("127.0.0.1:50005", "", "") {
		t.Fatal("direct loopback exceeded its per-IP quota")
	}
}
