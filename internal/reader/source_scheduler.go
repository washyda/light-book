package reader

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"sync"

	"golang.org/x/net/publicsuffix"
)

const (
	sourceJobLimit              = 64
	sourceBackgroundLimit       = 48
	sourceDomainLimit           = 3
	sourceDomainBackgroundLimit = 2
)

type backgroundSourceKey struct{}
type heldSourceDomainKey struct{}

func backgroundSourceContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, backgroundSourceKey{}, true)
}

// ChapterReadAheadContext keeps speculative prefetches out of the slots
// reserved for chapters that a reader explicitly opened.
func ChapterReadAheadContext(ctx context.Context) context.Context {
	return backgroundSourceContext(ctx)
}

func isBackgroundSource(ctx context.Context) bool {
	return ctx.Value(backgroundSourceKey{}) == true || probingSource(ctx)
}

func takeSourceSlot(ctx context.Context, slots chan struct{}, wait bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !wait {
		select {
		case slots <- struct{}{}:
			return nil
		default:
			return ErrNetworkBusy
		}
	}
	select {
	case slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Discovery and catalog probes can use spare capacity but cannot occupy the
// 16 slots available to user-driven work when discovery is saturated.
func (e *Engine) acquireSourceJob(ctx context.Context, wait bool) (func(), error) {
	return takeSourceBudget(ctx, e.slots, e.background, wait)
}

func (e *Engine) acquireDomainJob(ctx context.Context, endpoint *url.URL, wait bool) (context.Context, func(), error) {
	domain := sourceDomain(endpoint)
	// Wait for the site before taking shared job capacity. Traffic queued
	// behind one slow site must not prevent other sites from starting.
	releaseDomain, err := e.domains.acquire(ctx, domain, isBackgroundSource(ctx))
	if err != nil {
		return ctx, nil, err
	}
	releaseJob, err := e.acquireSourceJob(ctx, wait)
	if err != nil {
		releaseDomain()
		return ctx, nil, err
	}
	return context.WithValue(ctx, heldSourceDomainKey{}, domain), func() {
		releaseJob()
		releaseDomain()
	}, nil
}

func takeSourceBudget(ctx context.Context, total, background chan struct{}, wait bool) (func(), error) {
	bg := isBackgroundSource(ctx)
	if bg {
		if err := takeSourceSlot(ctx, background, wait); err != nil {
			return nil, err
		}
	}
	if err := takeSourceSlot(ctx, total, wait); err != nil {
		if bg {
			<-background
		}
		return nil, err
	}
	return func() {
		<-total
		if bg {
			<-background
		}
	}, nil
}

func sourceDomain(u *url.URL) string {
	name, _ := sourceDNSName(u.Hostname())
	if site, err := publicsuffix.EffectiveTLDPlusOne(name); err == nil {
		return site
	}
	return name
}

type sourceDomainLimiter struct {
	mu    sync.Mutex
	byKey map[string]*sourceDomainState
}

type sourceDomainState struct {
	active, background, waiters int
	changed                     chan struct{}
}

func (l *sourceDomainLimiter) acquire(ctx context.Context, key string, background bool) (func(), error) {
	l.mu.Lock()
	if l.byKey == nil {
		l.byKey = make(map[string]*sourceDomainState)
	}
	state := l.byKey[key]
	if state == nil {
		state = &sourceDomainState{changed: make(chan struct{})}
		l.byKey[key] = state
	}
	state.waiters++
	for {
		if err := ctx.Err(); err != nil {
			state.waiters--
			l.prune(key, state)
			l.mu.Unlock()
			return nil, err
		}
		if state.active < sourceDomainLimit && (!background || state.background < sourceDomainBackgroundLimit) {
			state.waiters--
			state.active++
			if background {
				state.background++
			}
			l.mu.Unlock()
			return func() {
				l.mu.Lock()
				defer l.mu.Unlock()
				state.active--
				if background {
					state.background--
				}
				close(state.changed)
				state.changed = make(chan struct{})
				l.prune(key, state)
			}, nil
		}
		changed := state.changed
		l.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
		}
		l.mu.Lock()
	}
}

func (l *sourceDomainLimiter) prune(key string, state *sourceDomainState) {
	if state.active == 0 && state.waiters == 0 {
		delete(l.byKey, key)
	}
}

func (e *Engine) probeSlotsAvailable() bool {
	return len(e.background) < cap(e.background) && len(e.slots) < cap(e.slots)
}

// MaxConnsPerHost does not bound multiplexed HTTP/2 requests. Keep a real
// site quota until the body is closed, including after same-site redirects.
func (e *Engine) doSource(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	domain := sourceDomain(req.URL)
	if ctx.Value(heldSourceDomainKey{}) == domain {
		return e.client.Do(req)
	}
	var release func()
	var err error
	if probingSource(ctx) {
		ctx, release, err = e.acquireDomainJob(ctx, req.URL, false)
		if err != nil {
			return nil, err
		}
		req = req.WithContext(ctx)
	} else {
		release, err = e.domains.acquire(ctx, domain, isBackgroundSource(ctx))
		if err != nil {
			return nil, err
		}
	}
	res, err := e.client.Do(req)
	if err != nil {
		release()
		return res, err
	}
	res.Body = &sourceSlotBody{ReadCloser: res.Body, release: release}
	return res, nil
}

type sourceSlotBody struct {
	io.ReadCloser
	release func()
	once    sync.Once
}

func (b *sourceSlotBody) Close() error {
	defer b.once.Do(b.release)
	return b.ReadCloser.Close()
}
