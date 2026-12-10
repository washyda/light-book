package reader

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

func sourceURLForTest(t *testing.T, text string) *url.URL {
	t.Helper()
	u, err := url.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestSourceURLRejectsNonPublicNamesAndDowngrades(t *testing.T) {
	for _, input := range []string{
		"https://localhost/", "https://book.local/", "https://book。local/", "https://book.internal/",
		"https://book.home.arpa/", "https://book..example/",
		"https://127.0.0.1/", "https://127.1/", "https://[::1]/", "https://book.example:8443/",
		"https://user@book.example/", "https:book.example",
	} {
		if safeURL(sourceURLForTest(t, input)) {
			t.Errorf("unexpected outbound destination allowed: %s", input)
		}
	}
	for _, input := range []string{"https://books.example:443/", "https://BOOKS.example./", "https://图书.example/"} {
		if !safeURL(sourceURLForTest(t, input)) {
			t.Errorf("public-form hostname rejected: %s", input)
		}
	}
	for _, input := range []string{"192.88.99.1", "2600:abcd::1%eth0"} {
		if allowedIP(netip.MustParseAddr(input)) {
			t.Errorf("non-public address class permitted: %s", input)
		}
	}
	plain := sourceURLForTest(t, "http://books.example/")
	tls := sourceURLForTest(t, "https://books.example/")
	if !sameSite(plain, tls) || sameSite(tls, plain) {
		t.Fatal("source URL policy should permit an upgrade but not a downgrade")
	}
	if sameSite(sourceURLForTest(t, "https://first.github.io/"), sourceURLForTest(t, "https://second.github.io/")) {
		t.Fatal("unrelated sites on a shared private suffix must stay separate")
	}
}

func TestReaderSearchRestrictsQuerySubstitutionToPathAndQuery(t *testing.T) {
	base := sourceURLForTest(t, "https://books.example/")
	for _, invalid := range []string{
		"https://{{key}}.books.example/search",
		"https://search-{{key}}.books.example/search",
		"/search#{{key}}",
	} {
		if _, err := searchSourceURL("novel", rules{SearchURL: invalid}, base); !errors.Is(err, ErrUnsupported) {
			t.Errorf("keyword substitution accepted outside path/query in %q: %v", invalid, err)
		}
	}
	for _, valid := range []string{"/search?keyword={{key}}", "https://search.books.example/search/{{key}}", "{{source.getKey()}}search?q={{key}}&p={{page}}"} {
		u, err := searchSourceURL("山与海", rules{SearchURL: valid}, base)
		if err != nil || u == nil || !sameSite(base, u) || !strings.Contains(u.String(), "%E5%B1%B1") {
			t.Errorf("fixed-host query template failed for %q: %v %v", valid, u, err)
		}
	}
}

func TestSourceRedirectUsesNoReferrerAndCancelsDowngrade(t *testing.T) {
	e := NewEngine(nil)
	for _, tc := range []struct {
		name, target string
		wantCalls    int
		wantErr      bool
	}{
		{"same source", "https://search.books.example/result", 2, false},
		{"unrelated site", "https://other.example/result", 1, true},
		{"downgrade", "http://books.example/result", 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			e.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Header.Get("Referer") != "" || req.Header.Get("Cookie") != "" {
					t.Fatal("source request carried referer or cookies")
				}
				if calls == 1 {
					return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {tc.target}, "Set-Cookie": {"sid=safe-fixture"}}, Body: http.NoBody, Request: req}, nil
				}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader("<p>正常内容</p>")), Request: req}, nil
			})
			start := sourceURLForTest(t, "https://books.example/search?q=book")
			_, _, err := e.document(context.Background(), start)
			if (err != nil) != tc.wantErr || calls != tc.wantCalls {
				t.Fatalf("redirect calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestSourceDocumentBoundsDOMBeforeRules(t *testing.T) {
	e := NewEngine(nil)
	for _, tc := range []struct {
		name, body string
		wantErr    bool
	}{
		{"normal", "<article><p>一段正文</p></article>", false},
		{"size", strings.Repeat("x", maxSourceResponseBytes+1), true},
		{"nodes", strings.Repeat("<span></span>", maxSourceTreeNodes+1), true},
		{"depth", strings.Repeat("<div>", maxSourceTreeDepth+1) + strings.Repeat("</div>", maxSourceTreeDepth+1), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/html; charset=UTF-8"}}, Body: io.NopCloser(strings.NewReader(tc.body)), Request: req}, nil
			})
			u := sourceURLForTest(t, "https://books.example/chapter")
			_, _, err := e.document(context.Background(), u)
			if (err != nil) != tc.wantErr {
				t.Fatalf("document error = %v, want rejection: %v", err, tc.wantErr)
			}
		})
	}
}
