package reader

import (
	"crypto/sha256"
	"encoding/json"
	"sync"
	"time"
)

const (
	catalogCacheTTL      = 5 * time.Minute
	catalogCacheBytes    = 8 << 20
	catalogCacheMaxEntry = 1 << 20
	catalogCacheEntries  = 48
)

type catalogCacheKey struct {
	source, address string
	rules           [32]byte
}

func newCatalogCacheKey(source, address string, sourceRules rules) catalogCacheKey {
	encoded, _ := json.Marshal(sourceRules)
	return catalogCacheKey{source, address, sha256.Sum256(encoded)}
}

type catalogCacheEntry struct {
	book    Book
	bytes   int
	expires time.Time
}

type catalogCache struct {
	mu      sync.Mutex
	entries map[catalogCacheKey]catalogCacheEntry
	bytes   int
}

func (c *catalogCache) get(key catalogCacheKey, now time.Time) (Book, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if ok && !now.Before(entry.expires) {
		delete(c.entries, key)
		c.bytes -= entry.bytes
		return Book{}, false
	}
	return entry.book, ok
}

func (c *catalogCache) put(key catalogCacheKey, book Book, now time.Time) {
	if len(book.Chapters) == 0 || book.tocPartial {
		return
	}
	bytes := len(key.source) + len(key.address) + len(book.coverURL) + 256
	for _, chapter := range book.Chapters {
		bytes += len(chapter.Title) + len(chapter.URL) + len(chapter.Text) + 64
	}
	if bytes > catalogCacheMaxEntry {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[catalogCacheKey]catalogCacheEntry)
	}
	for k, entry := range c.entries {
		if k == key || !now.Before(entry.expires) {
			delete(c.entries, k)
			c.bytes -= entry.bytes
		}
	}
	for len(c.entries) >= catalogCacheEntries || c.bytes+bytes > catalogCacheBytes {
		var oldest catalogCacheKey
		var expires time.Time
		for k, entry := range c.entries {
			if expires.IsZero() || entry.expires.Before(expires) {
				oldest, expires = k, entry.expires
			}
		}
		c.bytes -= c.entries[oldest].bytes
		delete(c.entries, oldest)
	}
	// Titles in the catalog are source metadata, but the display title and
	// author belong to the caller's saved book. Fill them on cache hits.
	book.Title, book.Author = "", ""
	c.entries[key] = catalogCacheEntry{book, bytes, now.Add(catalogCacheTTL)}
	c.bytes += bytes
}
