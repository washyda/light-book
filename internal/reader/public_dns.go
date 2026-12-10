package reader

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

var syntheticIPv4 = netip.MustParsePrefix("198.18.0.0/15")
var errDNSNameError = errors.New("public resolver confirmed NXDOMAIN")

type dnsFallback func(context.Context, string) ([]netip.Addr, error)

// Public source requests always dial a verified IP. Some DNS proxies return
// only benchmark-range placeholders, so resolve those names independently
// instead of dialing a placeholder or accepting a private answer.
func safeSourceAddresses(ctx context.Context, host string, ips []netip.Addr, fallback dnsFallback) ([]netip.Addr, error) {
	syntheticOnly := len(ips) > 0
	for _, ip := range ips {
		syntheticOnly = syntheticOnly && syntheticIPv4.Contains(ip.Unmap())
	}
	if syntheticOnly {
		var err error
		ips, err = fallback(ctx, host)
		if err != nil {
			if probingSource(ctx) && errors.Is(err, errDNSNameError) {
				return nil, &sourceDNSMissingError{host: host}
			}
			return nil, ErrFetch
		}
	}
	if len(ips) == 0 {
		return nil, ErrFetch
	}
	for _, ip := range ips {
		if !allowedIP(ip) {
			return nil, ErrFetch
		}
	}
	return ips, nil
}

type publicResolver struct {
	client   *http.Client
	endpoint string
	mu       sync.Mutex
	cache    map[string]cachedDNS
}

type cachedDNS struct {
	addrs   []netip.Addr
	expires time.Time
}

var sourcePublicDNS = newPublicResolver()

// Source fetches use AliDNS only for synthetic addresses. Probes also use it
// to corroborate a negative system response. A fixed TLS hostname and public
// endpoints prevent proxy DNS rules from redirecting this lookup.
func newPublicResolver() *publicResolver {
	const server = "dns.alidns.com"
	dialer := net.Dialer{Timeout: 850 * time.Millisecond}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if address != server+":443" {
				return nil, ErrFetch
			}
			for _, ip := range []string{"223.5.5.5:443", "223.6.6.6:443"} {
				if conn, err := dialer.DialContext(ctx, network, ip); err == nil {
					return conn, nil
				}
			}
			return nil, ErrFetch
		},
		TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12, ServerName: server},
		ForceAttemptHTTP2: true, TLSHandshakeTimeout: 1200 * time.Millisecond,
		MaxResponseHeaderBytes: 64 << 10,
		MaxConnsPerHost:        8, MaxIdleConnsPerHost: 4, IdleConnTimeout: 30 * time.Second,
	}
	return &publicResolver{
		endpoint: "https://" + server + "/dns-query",
		client: &http.Client{Transport: transport, Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
		cache: map[string]cachedDNS{},
	}
}

func (r *publicResolver) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	host, ok := sourceDNSName(host)
	if !ok {
		return nil, ErrFetch
	}
	name, err := dnsmessage.NewName(host + ".")
	if err != nil {
		return nil, ErrFetch
	}
	now := time.Now()
	r.mu.Lock()
	cached, ok := r.cache[host]
	r.mu.Unlock()
	if ok && now.Before(cached.expires) {
		return cached.addrs, nil
	}

	// Look up both families to reject a non-public answer regardless of the
	// IP family it uses. The second request runs concurrently with the first.
	type answer struct {
		addrs []netip.Addr
		ttl   time.Duration
		err   error
	}
	ipv6 := make(chan answer, 1)
	go func() {
		ips, ttl, err := r.query(ctx, name, dnsmessage.TypeAAAA)
		ipv6 <- answer{ips, ttl, err}
	}()
	ips, ttl, err := r.query(ctx, name, dnsmessage.TypeA)
	aaaa := <-ipv6
	if err == errDNSNameError && aaaa.err == errDNSNameError {
		return nil, errDNSNameError
	}
	if err != nil || aaaa.err != nil {
		return nil, ErrFetch
	}
	if len(ips) == 0 || (len(aaaa.addrs) > 0 && aaaa.ttl < ttl) {
		ttl = aaaa.ttl
	}
	ips = append(ips, aaaa.addrs...)
	for _, ip := range ips {
		if !allowedIP(ip) {
			return nil, ErrFetch
		}
	}
	if len(ips) == 0 {
		ttl = 15 * time.Second
	}
	if ttl > 0 {
		r.mu.Lock()
		if len(r.cache) >= 4096 {
			for key, entry := range r.cache {
				if now.After(entry.expires) {
					delete(r.cache, key)
				}
			}
		}
		if len(r.cache) < 4096 {
			r.cache[host] = cachedDNS{addrs: ips, expires: now.Add(min(ttl, 5*time.Minute))}
		}
		r.mu.Unlock()
	}
	return ips, nil
}

func (r *publicResolver) query(ctx context.Context, name dnsmessage.Name, typ dnsmessage.Type) ([]netip.Addr, time.Duration, error) {
	question := dnsmessage.Question{Name: name, Type: typ, Class: dnsmessage.ClassINET}
	msg := dnsmessage.Message{Header: dnsmessage.Header{RecursionDesired: true}, Questions: []dnsmessage.Question{question}}
	wire, err := msg.Pack()
	if err != nil {
		return nil, 0, ErrFetch
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.endpoint+"?dns="+base64.RawURLEncoding.EncodeToString(wire), nil)
	if err != nil {
		return nil, 0, ErrFetch
	}
	req.Header.Set("Accept", "application/dns-message")
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, 0, ErrFetch
	}
	defer resp.Body.Close()
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || err != nil || mediaType != "application/dns-message" {
		return nil, 0, ErrFetch
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
	if err != nil || len(body) == 65536 || msg.Unpack(body) != nil || !msg.Response || msg.Truncated || msg.ID != 0 ||
		len(msg.Questions) != 1 || !strings.EqualFold(msg.Questions[0].Name.String(), name.String()) ||
		msg.Questions[0].Type != typ || msg.Questions[0].Class != dnsmessage.ClassINET {
		return nil, 0, ErrFetch
	}
	if msg.RCode == dnsmessage.RCodeNameError {
		// A broken CNAME can leave the origin's DNS name itself in place.
		// Only a negative answer for the original question counts as NXDOMAIN.
		if len(msg.Answers) != 0 {
			return nil, 0, ErrFetch
		}
		return nil, 0, errDNSNameError
	}
	if msg.RCode != dnsmessage.RCodeSuccess {
		return nil, 0, ErrFetch
	}
	return dnsAnswerAddresses(msg.Answers, name.String(), typ)
}

func dnsAnswerAddresses(answers []dnsmessage.Resource, host string, typ dnsmessage.Type) ([]netip.Addr, time.Duration, error) {
	var ips []netip.Addr
	ttl := 5 * time.Minute
	for range 9 {
		next := ""
		seenCNAME := false
		for _, answer := range answers {
			if answer.Header.Class != dnsmessage.ClassINET || !strings.EqualFold(answer.Header.Name.String(), host) {
				continue
			}
			switch item := answer.Body.(type) {
			case *dnsmessage.CNAMEResource:
				if seenCNAME {
					return nil, 0, ErrFetch
				}
				seenCNAME = true
				next = item.CNAME.String()
				ttl = min(ttl, time.Duration(answer.Header.TTL)*time.Second)
			case *dnsmessage.AResource:
				if typ == dnsmessage.TypeA {
					ips = append(ips, netip.AddrFrom4(item.A))
					ttl = min(ttl, time.Duration(answer.Header.TTL)*time.Second)
				}
			case *dnsmessage.AAAAResource:
				if typ == dnsmessage.TypeAAAA {
					ips = append(ips, netip.AddrFrom16(item.AAAA))
					ttl = min(ttl, time.Duration(answer.Header.TTL)*time.Second)
				}
			}
		}
		if next == "" {
			return ips, ttl, nil
		}
		host = next
	}
	return nil, 0, ErrFetch
}
