package icons

import (
	"container/list"
	"sync"
	"time"
)

// cacheEntry is one cached icon. A fallback entry remembers that the fetch
// failed so initials keep serving without hammering a down host; it expires
// ten times sooner than a real icon (the catalog's card-cache convention).
type cacheEntry struct {
	key         string
	data        []byte
	contentType string
	at          time.Time
	fallback    bool
}

// byteCache is a small LRU with a TTL, keyed by agent name + source URL.
type byteCache struct {
	mu      sync.Mutex
	max     int
	ttl     time.Duration
	now     func() time.Time
	ll      *list.List
	entries map[string]*list.Element
}

func newByteCache(max int, ttl time.Duration, now func() time.Time) *byteCache {
	return &byteCache{max: max, ttl: ttl, now: now, ll: list.New(), entries: map[string]*list.Element{}}
}

func (c *byteCache) get(key string) (cacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok {
		return cacheEntry{}, false
	}
	e := el.Value.(*cacheEntry)
	ttl := c.ttl
	if e.fallback {
		ttl /= 10
	}
	if c.now().Sub(e.at) >= ttl {
		c.ll.Remove(el)
		delete(c.entries, key)
		return cacheEntry{}, false
	}
	c.ll.MoveToFront(el)
	return *e, true
}

func (c *byteCache) put(e cacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[e.key]; ok {
		el.Value = &e
		c.ll.MoveToFront(el)
		return
	}
	c.entries[e.key] = c.ll.PushFront(&e)
	for c.ll.Len() > c.max {
		oldest := c.ll.Back()
		if oldest == nil {
			break
		}
		c.ll.Remove(oldest)
		delete(c.entries, oldest.Value.(*cacheEntry).key)
	}
}
