package reader

import (
	"context"
	"crypto/sha256"
	"net/url"
	"slices"
	"sync"
	"time"

	"light-book/internal/catalog"
)

type searchCandidate struct {
	source    catalog.Source
	rules     rules
	origin    *url.URL
	domain    string
	revision  [32]byte
	order     int
	suspected bool
}

type searchCandidateCache struct {
	mu         sync.Mutex
	revision   uint64
	candidates []searchCandidate
}

func (e *Engine) searchCandidates(ctx context.Context) []searchCandidate {
	cache := &e.search.candidates
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if ctx.Err() != nil {
		return nil
	}
	sources, revision := e.catalog.SearchSources(cache.revision)
	if revision == cache.revision {
		return cache.candidates
	}
	out := make([]searchCandidate, 0, len(sources))
	for _, item := range sources {
		if ctx.Err() != nil {
			return nil
		}
		r, ok := compatible(item.Source, item.Raw)
		if !ok {
			continue
		}
		origin, err := url.Parse(item.URL)
		if err == nil {
			out = append(out, searchCandidate{
				source: item.Source, rules: r, origin: origin, domain: sourceDomain(origin),
				revision: sha256.Sum256(item.Raw), suspected: item.Suspected,
			})
		}
	}
	// Result variants also follow this ordering, so a still-working flagged
	// mirror remains available without displacing a normal default source.
	slices.SortStableFunc(out, func(a, b searchCandidate) int {
		switch {
		case a.suspected && !b.suspected:
			return 1
		case !a.suspected && b.suspected:
			return -1
		default:
			return 0
		}
	})
	for i := range out {
		out[i].order = i
	}
	cache.candidates, cache.revision = out, revision
	return out
}

func (a *aggregateState) order(candidates []searchCandidate) []*searchCandidate {
	if len(candidates) == 0 {
		return nil
	}
	now := time.Now()
	var tiers [5][]*searchCandidate
	a.mu.RLock()
	// Rotating equal-priority sources lets an unreachable block of upstream
	// mirrors stop dominating the deadline on repeated searches.
	start := int((a.round.Add(1) - 1) * 137 % uint64(len(candidates)))
	for i := range candidates {
		c := &candidates[(start+i)%len(candidates)]
		health := a.health[c.source.ID]
		tier := 2
		switch {
		case c.suspected:
			tier = 4
		case health.failed && now.Sub(health.at) < 3*time.Minute:
			tier = 3
		case c.source.Origin == "local":
			tier = 0
		case health.found && now.Sub(health.at) < 30*time.Minute:
			tier = 1
		}
		tiers[tier] = append(tiers[tier], c)
	}
	a.mu.RUnlock()
	ordered := make([]*searchCandidate, 0, len(candidates))
	seen := make(map[string]bool, len(candidates))
	var mirrors []*searchCandidate
	for _, tier := range tiers {
		for _, source := range tier {
			host := source.domain
			if seen[host] {
				mirrors = append(mirrors, source)
			} else {
				seen[host] = true
				ordered = append(ordered, source)
			}
		}
	}
	return append(ordered, mirrors...)
}
