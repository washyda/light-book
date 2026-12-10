package reader

import (
	"container/list"
	"context"
	"sync"
	"time"
)

const (
	searchHitCacheEntries  = 1536
	searchHitCacheMaxBytes = 8 << 20
	searchHitTTL           = 90 * time.Second
	searchMissTTL          = 15 * time.Second
)

type searchHitKey struct {
	source   string
	revision [32]byte
	endpoint string
}

type cachedSearchHits struct {
	key       searchHitKey
	hits      []searchHit
	weight    int
	expiresAt time.Time
}

type pendingSearchHits struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	hits    []searchHit
	err     error
}

// Cache parser output, never user-bound tickets or raw HTML. A subscriber
// leaving cancels the upstream request only when nobody else is waiting.
type searchHitCache struct {
	mu      sync.Mutex
	entries map[searchHitKey]*list.Element
	recent  list.List
	bytes   int
	pending map[searchHitKey]*pendingSearchHits
}

func (c *searchHitCache) lookup(ctx context.Context, key searchHitKey, fetch func(context.Context) ([]searchHit, error)) ([]searchHit, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if cached := c.entries[key]; cached != nil {
		value := cached.Value.(cachedSearchHits)
		if time.Now().Before(value.expiresAt) {
			c.recent.MoveToFront(cached)
			c.mu.Unlock()
			return value.hits, nil
		}
		c.remove(cached)
	}
	work := c.pending[key]
	if work == nil {
		if c.pending == nil {
			c.pending = make(map[searchHitKey]*pendingSearchHits)
		}
		sharedCtx, cancel := context.WithCancel(backgroundSourceContext(context.Background()))
		work = &pendingSearchHits{done: make(chan struct{}), cancel: cancel}
		c.pending[key] = work
		go func() {
			defer cancel()
			work.hits, work.err = fetch(sharedCtx)
			c.mu.Lock()
			defer c.mu.Unlock()
			// The last waiter may have left and a fresh lookup may be running
			// now. An abandoned result must not overwrite that work.
			if c.pending[key] == work {
				delete(c.pending, key)
				if work.err == nil && sharedCtx.Err() == nil {
					c.store(key, work.hits)
				}
			}
			close(work.done)
		}()
	}
	work.waiters++
	c.mu.Unlock()

	select {
	case <-ctx.Done():
		c.mu.Lock()
		work.waiters--
		if work.waiters == 0 && c.pending[key] == work {
			delete(c.pending, key)
			work.cancel()
		}
		c.mu.Unlock()
		return nil, ctx.Err()
	case <-work.done:
		return work.hits, work.err
	}
}

// store and remove are called with the cache locked. Account for the strings
// behind URL and parser result structs as well as their slice/map overhead.
func (c *searchHitCache) store(key searchHitKey, hits []searchHit) {
	weight := 256 + len(key.endpoint) + len(key.source)
	for _, hit := range hits {
		weight += 256 + len(hit.title) + len(hit.author) + len(hit.intro) + len(hit.cover) + len(hit.address.String())
	}
	if weight > searchHitCacheMaxBytes {
		return
	}
	if c.entries == nil {
		c.entries = make(map[searchHitKey]*list.Element)
	}
	if old := c.entries[key]; old != nil {
		c.remove(old)
	}
	for c.recent.Len() >= searchHitCacheEntries || c.bytes+weight > searchHitCacheMaxBytes {
		c.remove(c.recent.Back())
	}
	ttl := searchHitTTL
	if len(hits) == 0 {
		ttl = searchMissTTL
	}
	c.entries[key] = c.recent.PushFront(cachedSearchHits{key: key, hits: hits, weight: weight, expiresAt: time.Now().Add(ttl)})
	c.bytes += weight
}

func (c *searchHitCache) remove(e *list.Element) {
	item := e.Value.(cachedSearchHits)
	delete(c.entries, item.key)
	c.recent.Remove(e)
	c.bytes -= item.weight
}
