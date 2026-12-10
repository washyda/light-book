package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"light-book/internal/catalog"
	"light-book/internal/database"
	"light-book/internal/httpapi"
)

func TestLocalListenerOnlyAllowsFixedLoopbackPorts(t *testing.T) {
	for _, addr := range []string{defaultAddress, "127.0.0.2:45238", "[::1]:45238"} {
		if err := validateLocalAddress(addr); err != nil {
			t.Errorf("%s rejected: %v", addr, err)
		}
	}
	for _, addr := range []string{":28823", "0.0.0.0:28823", "192.168.0.1:28823", "[::]:28823", "[::1%lo]:45238", "127.0.0.1:0", "127.0.0.1:65536"} {
		if err := validateLocalAddress(addr); err == nil {
			t.Errorf("unexpectedly accepted %s", addr)
		}
	}
}

func TestLocalIngressHonorsHTTPSOnlyFromLoopbackProxy(t *testing.T) {
	handler := localIngress(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, tc := range []struct {
		name, host, peer, proto, forwarded string
		status                             int
		strict                             bool
	}{
		{name: "local access", host: defaultAddress, peer: "127.0.0.1:50001", status: 204},
		{name: "local access on 127.0.0.2", host: "127.0.0.2:28823", peer: "127.0.0.2:50001", status: 204},
		{name: "public host from HTTPS via frpc", host: "reader.example.org", peer: "127.0.0.1:50001", proto: "https", status: 204, strict: true},
		{name: "public host from HTTPS via 127.0.0.2 proxy", host: "reader.example.org", peer: "127.0.0.2:50001", proto: "https", status: 204, strict: true},
		{name: "public host without HTTPS", host: "reader.example.org", peer: "127.0.0.1:50001", status: 426},
		{name: "ambiguous HTTPS assertion", host: "reader.example.org", peer: "127.0.0.1:50001", proto: "https,http", status: 426},
		{name: "loopback host forwarded plain HTTP", host: defaultAddress, peer: "127.0.0.1:50001", proto: "http", status: 426},
		{name: "loopback host ambiguous forwarded proto", host: defaultAddress, peer: "127.0.0.1:50001", proto: "https,http", status: 426},
		{name: "loopback host forwarded external client", host: defaultAddress, peer: "127.0.0.2:50001", forwarded: "198.51.100.7", status: 426},
		{name: "nonloopback peer", host: "reader.example.org", peer: "192.0.2.2:50001", proto: "https", status: 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://"+tc.host+"/", nil)
			req.RemoteAddr = tc.peer
			if tc.proto != "" {
				req.Header.Set("X-Forwarded-Proto", tc.proto)
			}
			if tc.forwarded != "" {
				req.Header.Set("X-Forwarded-For", tc.forwarded)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code != tc.status || (w.Header().Get("Strict-Transport-Security") != "") != tc.strict {
				t.Fatalf("status %d, HSTS %q", w.Code, w.Header().Get("Strict-Transport-Security"))
			}
			if tc.status == http.StatusUpgradeRequired {
				if w.Header().Get("Upgrade") != "TLS/1.2" || w.Header().Get("Connection") != "Upgrade" || w.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("missing upgrade headers: %+v", w.Header())
				}
			}
		})
	}
}

func TestFRPIngressWorksWithSecureAdminSession(t *testing.T) {
	db, err := database.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store, err := catalog.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := database.OpenAdminSessions(db, "ingress-test-password")
	if err != nil {
		t.Fatal(err)
	}
	h := localIngress(httpapi.NewWithSourceHealth(store, catalog.NewSyncer(store), nil, nil, "ingress-test-password", nil, nil, sessions))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://reader.example.org/api/v1/admin/login",
		strings.NewReader(`{"password":"ingress-test-password"}`))
	req.RemoteAddr = "127.0.0.1:45238"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://reader.example.org")
	h.ServeHTTP(w, req)
	cookies := w.Result().Cookies()
	if w.Code != 200 || len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly ||
		cookies[0].Name != "__Host-lightbook_admin_session" {
		t.Fatalf("expected successful secure login, status %d", w.Code)
	}
}
