package httpapi

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type transportKey struct{}
type shutdownContextKey struct{}

var lastMissingForwardedWarn atomic.Int64

const missingForwardedWarnInterval = 5 * time.Minute

// WithShutdownContext attaches a context cancelled immediately when graceful
// shutdown begins so streaming endpoints exit promptly while short writes drain.
func WithShutdownContext(next http.Handler, shutdown context.Context) http.Handler {
	if shutdown == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), shutdownContextKey{}, shutdown)))
	})
}

func streamContext(ctx context.Context) (context.Context, context.CancelFunc) {
	shutdown, _ := ctx.Value(shutdownContextKey{}).(context.Context)
	if shutdown == nil {
		return ctx, func() {}
	}
	derived, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(shutdown, cancel)
	return derived, func() {
		stop()
		cancel()
	}
}

type requestTransport struct {
	https              bool
	forwarded          bool
	forwardedPlainHTTP bool
	client             netip.Addr
}

func remoteIP(remote string) netip.Addr {
	if addr, err := netip.ParseAddrPort(remote); err == nil {
		return addr.Addr().Unmap().WithZone("")
	}
	addr, _ := netip.ParseAddr(remote)
	return addr.Unmap().WithZone("")
}

func trustedPeer(addr netip.Addr, trusted []netip.Prefix) bool {
	if !addr.IsValid() {
		return false
	}
	for _, p := range trusted {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// TrustedProxyMiddleware recognizes forwarded transport facts only when the
// immediate TCP peer is explicitly trusted. The trusted edge must overwrite
// X-Forwarded-Proto and append (or overwrite) X-Forwarded-For with its client IP.
// It must preserve the public Host. Other forwarded headers are not used.
func TrustedProxyMiddleware(next http.Handler, prefixes []netip.Prefix) http.Handler {
	if len(prefixes) == 0 {
		return next
	}
	trusted := append([]netip.Prefix(nil), prefixes...)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer := remoteIP(r.RemoteAddr)
		if !trustedPeer(peer, trusted) {
			next.ServeHTTP(w, r)
			return
		}
		protoValues := r.Header.Values("X-Forwarded-Proto")
		forwardedFor := r.Header.Values("X-Forwarded-For")
		facts := requestTransport{
			https:     r.TLS != nil,
			forwarded: len(protoValues) > 0 || len(forwardedFor) > 0,
			client:    peer,
		}
		if len(protoValues) == 1 {
			switch strings.ToLower(strings.TrimSpace(protoValues[0])) {
			case "https":
				facts.https = true
			case "http":
				facts.https = false
			}
		}
		if len(protoValues) > 0 && !facts.https {
			facts.forwardedPlainHTTP = true
		}
		if addr := forwardedClientIP(forwardedFor, trusted); addr.IsValid() {
			facts.client = addr
		} else if len(protoValues) > 0 {
			warnMissingForwardedClientIP(peer, len(forwardedFor) > 0)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), transportKey{}, facts)))
	})
}

func warnMissingForwardedClientIP(peer netip.Addr, present bool) {
	now := time.Now().UnixNano()
	prev := lastMissingForwardedWarn.Load()
	if prev != 0 && time.Duration(now-prev) < missingForwardedWarnInterval {
		return
	}
	if !lastMissingForwardedWarn.CompareAndSwap(prev, now) {
		return
	}
	slog.Warn("可信代理请求缺少有效的 X-Forwarded-For，客户端将回退共享代理限流桶", "peer", peer.String(), "header_present", present)
}

func parseForwardedAddr(raw string) (netip.Addr, bool) {
	token := strings.TrimSpace(raw)
	if addr, err := netip.ParseAddr(token); err == nil && addr.Zone() == "" {
		return addr.Unmap(), true
	}
	if ap, err := netip.ParseAddrPort(token); err == nil && ap.Addr().Zone() == "" {
		return ap.Addr().Unmap(), true
	}
	return netip.Addr{}, false
}

func forwardedClientIP(values []string, trusted []netip.Prefix) netip.Addr {
	if len(values) == 0 {
		return netip.Addr{}
	}
	// Scan right-to-left. Values to the left of the first untrusted peer
	// were supplied by that peer and are not authoritative.
	var hops, bytes int
	for i := len(values) - 1; i >= 0; i-- {
		raw := values[i]
		for {
			separator := strings.LastIndexByte(raw, ',')
			last := raw[separator+1:]
			bytes += len(last)
			hops++
			if bytes > 2048 || hops > 16 {
				return netip.Addr{}
			}
			addr, ok := parseForwardedAddr(last)
			if !ok {
				return netip.Addr{}
			}
			if !trustedPeer(addr, trusted) {
				return addr
			}
			if separator < 0 {
				break
			}
			raw = raw[:separator]
		}
	}
	return netip.Addr{}
}

// RequestHTTPS reports verified direct TLS or HTTPS reported by a trusted edge.
func RequestHTTPS(r *http.Request) bool {
	if facts, ok := r.Context().Value(transportKey{}).(requestTransport); ok {
		return facts.https
	}
	return r.TLS != nil
}

// RequestClientIP reports the direct peer IP or the client IP forwarded by a trusted proxy.
func RequestClientIP(r *http.Request) netip.Addr {
	return requestClientIP(r)
}

// RequestForwardedPlainHTTP reports whether a trusted proxy sent X-Forwarded-Proto without verified HTTPS.
func RequestForwardedPlainHTTP(r *http.Request) bool {
	if facts, ok := r.Context().Value(transportKey{}).(requestTransport); ok {
		return facts.forwardedPlainHTTP
	}
	return false
}

func isDirectLoopbackLogin(r *http.Request) bool {
	if !remoteIP(r.RemoteAddr).IsLoopback() {
		return false
	}
	if facts, ok := r.Context().Value(transportKey{}).(requestTransport); ok && facts.forwarded {
		return false
	}
	return true
}

func requestClientIP(r *http.Request) netip.Addr {
	if facts, ok := r.Context().Value(transportKey{}).(requestTransport); ok {
		return facts.client
	}
	return remoteIP(r.RemoteAddr)
}

func originEndpoint(scheme, authority string) string {
	u, err := url.Parse(scheme + "://" + authority)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Host != authority {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if scheme == "https" {
			port = "443"
		}
	} else {
		p, err := strconv.ParseUint(port, 10, 16)
		if err != nil || p == 0 {
			return ""
		}
		port = strconv.FormatUint(p, 10)
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

func checkOrigin(w http.ResponseWriter, r *http.Request) bool {
	origins := r.Header.Values("Origin")
	ok := len(origins) <= 1
	if len(origins) == 1 {
		scheme := "http"
		if RequestHTTPS(r) {
			scheme = "https"
		}
		u, err := url.Parse(origins[0])
		want := originEndpoint(scheme, r.Host)
		ok = err == nil && u.Scheme == scheme && u.Opaque == "" && u.User == nil &&
			u.Path == "" && u.Fragment == "" && !u.ForceQuery && u.RawQuery == "" && !strings.Contains(origins[0], "#") &&
			want != "" && originEndpoint(scheme, u.Host) == want
	}
	for _, site := range r.Header.Values("Sec-Fetch-Site") {
		if site != "same-origin" && site != "none" {
			ok = false
		}
	}
	if !ok {
		writeError(w, http.StatusForbidden, "不允许跨站请求")
	}
	return ok
}
