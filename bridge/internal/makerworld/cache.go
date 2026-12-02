package makerworld

import (
	"sync"
	"time"
)

const (
	cacheTTL = 5 * time.Minute
	cacheMax = 256
)

type cacheEntry struct {
	v    any
	at   time.Time
	size int
}

// cache is a small TTL cache bounded by entry count and total byte size.
type cache struct {
	mu       sync.Mutex
	ttl      time.Duration
	max      int
	maxBytes int
	bytes    int
	now      func() time.Time
	m        map[string]cacheEntry
}

func newCache(ttl time.Duration, max int) *cache {
	return &cache{ttl: ttl, max: max, maxBytes: 48 << 20, now: time.Now, m: map[string]cacheEntry{}}
}

func (c *cache) get(key string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	if !ok {
		return nil, false
	}
	if c.now().Sub(e.at) > c.ttl {
		c.drop(key)
		return nil, false
	}
	return e.v, true
}

func (c *cache) put(key string, v any, size int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if size > c.maxBytes/2 {
		return
	}
	c.drop(key)
	if len(c.m) >= c.max || c.bytes+size > c.maxBytes {
		// Drop expired entries first; when still full, start over (simple and bounded).
		for k, e := range c.m {
			if c.now().Sub(e.at) > c.ttl {
				c.drop(k)
			}
		}
		if len(c.m) >= c.max || c.bytes+size > c.maxBytes {
			c.m, c.bytes = map[string]cacheEntry{}, 0
		}
	}
	c.m[key] = cacheEntry{v: v, at: c.now(), size: size}
	c.bytes += size
}

func (c *cache) drop(key string) {
	if e, ok := c.m[key]; ok {
		c.bytes -= e.size
		delete(c.m, key)
	}
}

func (c *cache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m, c.bytes = map[string]cacheEntry{}, 0
}
