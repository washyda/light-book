package reader

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestSafeSourceAddressesOnlyFallsBackForSyntheticDNS(t *testing.T) {
	t.Parallel()
	public := netip.MustParseAddr("223.5.5.5")
	fake := netip.MustParseAddr("198.18.20.42")
	private := netip.MustParseAddr("192.168.0.1")
	for _, tc := range []struct {
		name     string
		system   []netip.Addr
		fallback []netip.Addr
		called   bool
		valid    bool
	}{
		{"normal", []netip.Addr{public}, nil, false, true},
		{"synthetic", []netip.Addr{fake}, []netip.Addr{public}, true, true},
		{"private", []netip.Addr{private}, []netip.Addr{public}, false, false},
		{"mixed fake private", []netip.Addr{fake, private}, []netip.Addr{public}, false, false},
		{"mixed fake public", []netip.Addr{fake, public}, []netip.Addr{public}, false, false},
		{"private fallback", []netip.Addr{fake}, []netip.Addr{public, private}, true, false},
		{"synthetic fallback", []netip.Addr{fake}, []netip.Addr{fake}, true, false},
		{"empty", nil, []netip.Addr{public}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			addrs, err := safeSourceAddresses(context.Background(), "books.example", tc.system, func(_ context.Context, host string) ([]netip.Addr, error) {
				called = true
				if host != "books.example" {
					t.Fatalf("wrong lookup host %q", host)
				}
				return tc.fallback, nil
			})
			if called != tc.called || (err == nil) != tc.valid || (tc.valid && !slices.Equal(addrs, []netip.Addr{public})) {
				t.Fatalf("lookup=%v, addrs=%v, err=%v", called, addrs, err)
			}
		})
	}
}

func TestPublicDNSWireChecksFamiliesCNAMEAndCache(t *testing.T) {
	t.Parallel()
	alias := dnsmessage.MustNewName("target.example.")
	var requests atomic.Int64
	r := &publicResolver{endpoint: "https://resolver.example/dns-query", cache: make(map[string]cachedDNS)}
	r.client = &http.Client{Transport: fakeHTTP(func(req *http.Request) (*http.Response, error) {
		requests.Add(1)
		in, err := base64.RawURLEncoding.DecodeString(req.URL.Query().Get("dns"))
		if err != nil {
			return nil, err
		}
		var msg dnsmessage.Message
		if err := msg.Unpack(in); err != nil {
			return nil, err
		}
		msg.Response = true
		msg.RecursionAvailable = true
		q := msg.Questions[0]
		msg.Answers = append(msg.Answers, dnsmessage.Resource{
			Header: dnsmessage.ResourceHeader{Name: q.Name, Class: dnsmessage.ClassINET, TTL: 60},
			Body:   &dnsmessage.CNAMEResource{CNAME: alias},
		})
		var ip dnsmessage.ResourceBody
		if q.Type == dnsmessage.TypeA {
			ip = &dnsmessage.AResource{A: [4]byte{223, 5, 5, 5}}
		} else {
			ip = &dnsmessage.AAAAResource{AAAA: netip.MustParseAddr("2606:4700:4700::1111").As16()}
		}
		msg.Answers = append(msg.Answers, dnsmessage.Resource{
			Header: dnsmessage.ResourceHeader{Name: alias, Class: dnsmessage.ClassINET, TTL: 25}, Body: ip,
		})
		// Unrelated records in an answer must not become dial targets.
		msg.Answers = append(msg.Answers, dnsmessage.Resource{
			Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName("unrelated.example."), Class: dnsmessage.ClassINET, TTL: 1},
			Body:   &dnsmessage.AResource{A: [4]byte{127, 0, 0, 1}},
		})
		wire, err := msg.Pack()
		if err != nil {
			return nil, err
		}
		return &http.Response{
			StatusCode: 200, Header: http.Header{"Content-Type": {"application/dns-message"}},
			Body: io.NopCloser(strings.NewReader(string(wire))), Request: req,
		}, nil
	})}
	want := []netip.Addr{netip.MustParseAddr("223.5.5.5"), netip.MustParseAddr("2606:4700:4700::1111")}
	for _, host := range []string{"BOOKS.EXAMPLE", "books.example."} {
		ips, err := r.lookup(context.Background(), host)
		if err != nil || !slices.Equal(ips, want) {
			t.Fatalf("wire lookup: %v %v", ips, err)
		}
	}
	if requests.Load() != 2 {
		t.Fatalf("want two upstream requests (A and AAAA); got %d", requests.Load())
	}
	if ttl := time.Until(r.cache["books.example"].expires); ttl <= 0 || ttl > 25*time.Second {
		t.Fatalf("TTL not bounded by records: %s", ttl)
	}
}

func TestPublicDNSOnlyConfirmsConsistentNXDOMAIN(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		a    dnsmessage.RCode
		aaaa dnsmessage.RCode
		dead bool
	}{
		{"both families", dnsmessage.RCodeNameError, dnsmessage.RCodeNameError, true},
		{"only A", dnsmessage.RCodeNameError, dnsmessage.RCodeSuccess, false},
		{"no data", dnsmessage.RCodeSuccess, dnsmessage.RCodeSuccess, false},
		{"SERVFAIL", dnsmessage.RCodeServerFailure, dnsmessage.RCodeNameError, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &publicResolver{endpoint: "https://resolver.example/dns-query", cache: make(map[string]cachedDNS)}
			r.client = &http.Client{Transport: fakeHTTP(func(req *http.Request) (*http.Response, error) {
				in, err := base64.RawURLEncoding.DecodeString(req.URL.Query().Get("dns"))
				if err != nil {
					return nil, err
				}
				var msg dnsmessage.Message
				if err := msg.Unpack(in); err != nil {
					return nil, err
				}
				msg.Response = true
				if msg.Questions[0].Type == dnsmessage.TypeA {
					msg.RCode = tc.a
				} else {
					msg.RCode = tc.aaaa
				}
				wire, err := msg.Pack()
				if err != nil {
					return nil, err
				}
				return &http.Response{
					StatusCode: 200, Header: http.Header{"Content-Type": {"application/dns-message"}},
					Body: io.NopCloser(strings.NewReader(string(wire))), Request: req,
				}, nil
			})}
			_, err := r.lookup(context.Background(), "books.example")
			if (err == errDNSNameError) != tc.dead {
				t.Fatalf("lookup = %v, expected NXDOMAIN = %v", err, tc.dead)
			}
		})
	}
}
