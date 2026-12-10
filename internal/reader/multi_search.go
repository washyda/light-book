package reader

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const (
	searchWorkers       = 40
	searchBudget        = 20 * time.Second
	perSourceBudget     = 2600 * time.Millisecond
	maxSearchGroups     = 100
	maxSearchVariants   = 24
	searchUpdateEvery   = 450 * time.Millisecond
	searchProgressEvery = 900 * time.Millisecond
)

type SearchVariant struct {
	SourceID   string `json:"sourceId"`
	SourceName string `json:"sourceName"`
	Ticket     string `json:"ticket"`
}

type GroupedSearchResult struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	Author    string          `json:"author"`
	Intro     string          `json:"intro"`
	Cover     string          `json:"cover,omitempty"`
	Variants  []SearchVariant `json:"variants"`
	Relevance int             `json:"relevance"`
}

type SearchResponse struct {
	Results   []GroupedSearchResult `json:"results"`
	Available int                   `json:"available"`
	Searched  int                   `json:"searched"`
	Failed    int                   `json:"failed"`
}

type SearchUpdate struct {
	SearchResponse
	Complete bool `json:"complete"`
}

type aggregateState struct {
	requests   chan struct{}
	round      atomic.Uint64
	mu         sync.RWMutex
	health     map[string]sourceHealth
	hits       searchHitCache
	candidates searchCandidateCache
}

type sourceHealth struct {
	at     time.Time
	found  bool
	failed bool
}

func newAggregateState() *aggregateState {
	return &aggregateState{
		requests: make(chan struct{}, 4),
		health:   make(map[string]sourceHealth),
	}
}

func (a *aggregateState) record(sourceID string, found, failed bool) {
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.health) >= 8192 {
		for id, h := range a.health {
			if now.Sub(h.at) > 30*time.Minute {
				delete(a.health, id)
			}
		}
		if _, tracked := a.health[sourceID]; !tracked && len(a.health) >= 8192 {
			return
		}
	}
	prev := a.health[sourceID]
	// An empty search is not evidence that a source stopped returning
	// results for other queries. Retain the previous positive signal.
	if !found && !failed && prev.found && now.Sub(prev.at) < 30*time.Minute {
		return
	}
	a.health[sourceID] = sourceHealth{at: now, found: found, failed: failed}
}

func searchKeyword(keyword string) (string, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" || utf8.RuneCountInString(keyword) > 80 {
		return "", ErrInvalid
	}
	return keyword, nil
}

func (e *Engine) SearchAll(ctx context.Context, uid, keyword string) (SearchResponse, error) {
	return e.searchAll(ctx, uid, keyword, searchBudget)
}

// SearchAllUpdates makes signed, immediately usable results available while
// remaining sources are still being checked. Returning an error from update
// stops searching, as does canceling the caller's context.
func (e *Engine) SearchAllUpdates(ctx context.Context, uid, keyword string, update func(SearchUpdate) error) (SearchResponse, error) {
	return e.searchAllWithUpdates(ctx, uid, keyword, searchBudget, update)
}

func (e *Engine) searchAll(ctx context.Context, uid, keyword string, budget time.Duration) (SearchResponse, error) {
	return e.searchAllWithUpdates(ctx, uid, keyword, budget, nil)
}

// A deadline or failed website returns whatever other websites completed
// successfully. Canceling the HTTP request also cancels all outstanding work.
func (e *Engine) searchAllWithUpdates(ctx context.Context, uid, keyword string, budget time.Duration, update func(SearchUpdate) error) (SearchResponse, error) {
	out := SearchResponse{Results: []GroupedSearchResult{}}
	keyword, err := searchKeyword(keyword)
	if err != nil {
		return out, err
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	select {
	case e.search.requests <- struct{}{}:
		defer func() { <-e.search.requests }()
	default:
		return out, ErrNetworkBusy
	}
	candidates := e.searchCandidates(ctx)
	if err := ctx.Err(); err != nil {
		return out, err
	}
	out.Available = len(candidates)
	if len(candidates) == 0 {
		if update != nil {
			return out, update(SearchUpdate{SearchResponse: out, Complete: true})
		}
		return out, nil
	}
	searchCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	var tick <-chan time.Time
	if update != nil {
		if err := update(SearchUpdate{SearchResponse: out}); err != nil {
			return out, err
		}
		ticker := time.NewTicker(searchUpdateEvery)
		defer ticker.Stop()
		tick = ticker.C
	}

	ordered := e.search.order(candidates)
	type response struct {
		candidate *searchCandidate
		items     []searchHit
		err       error
	}
	workers := min(searchWorkers, len(candidates))
	responses := make(chan response, workers)
	var cursor atomic.Int64
	for range workers {
		go func() {
			for searchCtx.Err() == nil {
				index := int(cursor.Add(1) - 1)
				if index >= len(ordered) {
					break
				}
				candidate := ordered[index]
				items, err := e.runSearchCandidate(searchCtx, keyword, candidate)
				select {
				case responses <- response{candidate, items, err}:
				case <-searchCtx.Done():
					return
				}
			}
		}()
	}

	resultSets := make([][]searchHit, len(candidates))
	expires := time.Now().Add(15 * time.Minute).Unix()
	signed := make(map[searchHitRef]SearchResult)
	query := newSearchQuery(keyword)
	render := func() []GroupedSearchResult {
		return groupSearchResults(candidates, resultSets, query, func(ref searchHitRef) SearchResult {
			if ticket, ok := signed[ref]; ok {
				return ticket
			}
			ticket := e.signSearchHit(uid, candidates[ref.source].source.ID, resultSets[ref.source][ref.row], expires)
			if len(signed) < maxSearchGroups*maxSearchVariants {
				signed[ref] = ticket
			}
			return ticket
		})
	}
	var finished, lastSent int
	var lastUpdate time.Time
	var changed, exact, sentExact bool
	accept := func(r response) {
		finished++
		if r.err == nil {
			resultSets[r.candidate.order] = r.items
			out.Searched++
			changed = changed || len(r.items) > 0
			if update != nil && !exact {
				exact = slices.ContainsFunc(r.items, func(hit searchHit) bool {
					return query.matchesTitle(normalizeTitle(hit.title))
				})
			}
		} else {
			out.Failed++
		}
	}
	snapshot := func(complete bool) error {
		if changed {
			out.Results = render()
			changed = false
		}
		lastSent, lastUpdate, sentExact = finished, time.Now(), exact
		return update(SearchUpdate{SearchResponse: out, Complete: complete})
	}
collect:
	for finished < len(candidates) {
		select {
		case r := <-responses:
			accept(r)
			if update != nil && changed && (len(out.Results) == 0 || exact && !sentExact) && finished < len(candidates) {
				if err := snapshot(false); err != nil {
					return out, err
				}
			}
		case <-tick:
			if finished != lastSent && (changed || time.Since(lastUpdate) >= searchProgressEvery) {
				if err := snapshot(false); err != nil {
					return out, err
				}
			}
		case <-searchCtx.Done():
			// Keep any completed responses that were queued just before the
			// overall deadline rather than discard them nondeterministically.
			for {
				select {
				case r := <-responses:
					accept(r)
				default:
					break collect
				}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	out.Failed = out.Available - out.Searched
	if update != nil {
		err := snapshot(true)
		return out, err
	}
	if changed {
		out.Results = render()
	}
	return out, nil
}

func (e *Engine) runSearchCandidate(ctx context.Context, keyword string, c *searchCandidate) ([]searchHit, error) {
	endpoint, err := searchSourceURL(keyword, c.rules, c.origin)
	if err != nil {
		return nil, err
	}
	key := searchHitKey{source: c.source.ID, revision: c.revision, endpoint: endpoint.String()}
	return e.search.hits.lookup(ctx, key, func(ctx context.Context) ([]searchHit, error) {
		// Mirrors queued behind a site's quota must not occupy global slots
		// or be reported as failures just because local admission took time.
		admitted, release, err := e.acquireDomainJob(ctx, endpoint, true)
		if err != nil {
			return nil, err
		}
		defer release()
		fetchCtx, cancel := context.WithTimeout(admitted, perSourceBudget)
		defer cancel()
		hits, err := e.searchSourceHits(fetchCtx, c.rules, c.origin, endpoint)
		if ctx.Err() == nil {
			e.search.record(c.source.ID, len(hits) > 0, err != nil)
		}
		return hits, err
	})
}
