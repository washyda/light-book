package httpapi

import (
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

type loginGuard struct {
	mu      sync.Mutex
	buckets map[netip.Addr]loginBucket
	shared  loginBucket
	slots   chan struct{}
	perIP   int
	global  int
	window  time.Duration
}

type loginBucket struct {
	count int
	until time.Time
}

func newLoginGuard(perIP, global int, window time.Duration) loginGuard {
	return loginGuard{
		buckets: make(map[netip.Addr]loginBucket), slots: make(chan struct{}, 4),
		perIP: perIP, global: global, window: window,
	}
}

func loginNetwork(key netip.Addr) netip.Addr {
	// One local IPv6 network should not get a new allowance for every address.
	if key.Is6() {
		return netip.PrefixFrom(key, 64).Masked().Addr()
	}
	return key
}

func (g *loginGuard) take(r *http.Request) (func(), time.Duration) {
	directLoopback := isDirectLoopbackLogin(r)
	key := loginNetwork(requestClientIP(r))
	g.mu.Lock()
	defer g.mu.Unlock()

	now := time.Now()
	b, present := g.buckets[key]
	if !now.Before(b.until) {
		b = loginBucket{until: now.Add(g.window)}
	}
	if !directLoopback && !now.Before(g.shared.until) {
		g.shared = loginBucket{until: now.Add(g.window)}
	}
	if b.count >= g.perIP || (!directLoopback && g.shared.count >= g.global) {
		var retry time.Duration
		if b.count >= g.perIP {
			retry = b.until.Sub(now)
		}
		if !directLoopback && g.shared.count >= g.global {
			retry = max(retry, g.shared.until.Sub(now))
		}
		return nil, retry
	}
	if !present && len(g.buckets) >= 2048 {
		for host, bucket := range g.buckets {
			if !now.Before(bucket.until) {
				delete(g.buckets, host)
			}
		}
		if !directLoopback && len(g.buckets) >= 4096 {
			return nil, g.window
		}
	}
	select {
	case g.slots <- struct{}{}:
	default:
		return nil, time.Second
	}
	b.count++
	g.buckets[key] = b
	if !directLoopback {
		g.shared.count++
	}
	return func() { <-g.slots }, 0
}

func allowLogin(w http.ResponseWriter, r *http.Request, guard *loginGuard) func() {
	release, retry := guard.take(r)
	if release == nil {
		w.Header().Set("Retry-After", strconv.FormatInt(max(1, int64((retry+time.Second-1)/time.Second)), 10))
		writeError(w, http.StatusTooManyRequests, "登录尝试过多，请稍后重试")
	}
	return release
}

func sessionCookieScope(r *http.Request, name, path string) (string, string, bool) {
	if RequestHTTPS(r) {
		// The browser enforces Secure, Path=/ and omission of Domain for this
		// prefix, preventing a related subdomain from replacing the cookie.
		return "__Host-" + name, "/", true
	}
	return name, path, false
}
