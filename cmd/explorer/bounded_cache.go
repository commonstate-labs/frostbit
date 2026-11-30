package main

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

var errExplorerCacheBusy = errors.New("explorer cache loader budget exhausted")

type boundedCacheStats struct {
	Entries   int    `json:"entries"`
	UsedBytes int64  `json:"used_bytes"`
	MaxBytes  int64  `json:"max_bytes"`
	Inflight  int    `json:"inflight"`
	Hits      uint64 `json:"hits"`
	Misses    uint64 `json:"misses"`
}

                                                                             
                                                                              
                                                                              
                                                         
type boundedTTLCache[T any] struct {
	mu sync.Mutex

	entries  map[string]*boundedCacheEntry[T]
	inflight map[string]*boundedCacheLoad[T]

	maxEntries  int
	maxBytes    int64
	usedBytes   int64
	maxInflight int

	hits   atomic.Uint64
	misses atomic.Uint64
}

type boundedCacheEntry[T any] struct {
	value      T
	expiresAt  time.Time
	lastAccess time.Time
	bytes      int64
}

type boundedCacheLoad[T any] struct {
	done  chan struct{}
	value T
	err   error
	stale bool
}

func newBoundedTTLCache[T any](maxEntries int, maxBytes int64, maxInflight int) *boundedTTLCache[T] {
	if maxEntries <= 0 {
		maxEntries = 1
	}
	if maxBytes <= 0 {
		maxBytes = 1
	}
	if maxInflight <= 0 {
		maxInflight = 1
	}
	return &boundedTTLCache[T]{
		entries:     make(map[string]*boundedCacheEntry[T]),
		inflight:    make(map[string]*boundedCacheLoad[T]),
		maxEntries:  maxEntries,
		maxBytes:    maxBytes,
		maxInflight: maxInflight,
	}
}

func (c *boundedTTLCache[T]) Get(key string) (T, bool) {
	var zero T
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.retainedLocked(key, now)
	if entry == nil {
		return zero, false
	}
	entry.lastAccess = now
	c.hits.Add(1)
	return entry.value, true
}

func (c *boundedTTLCache[T]) retainedLocked(key string, now time.Time) *boundedCacheEntry[T] {
	entry := c.entries[key]
	if entry != nil && !now.Before(entry.expiresAt) {
		delete(c.entries, key)
		c.usedBytes -= entry.bytes
		return nil
	}
	return entry
}

func (c *boundedTTLCache[T]) GetOrLoad(ctx context.Context, key string, ttl time.Duration, loader func(context.Context) (T, int64, error)) (T, error) {
	return c.getOrRefresh(ctx, key, ttl, nil, func(ctx context.Context, _ T) (T, int64, error) {
		return loader(ctx)
	})
}

func (c *boundedTTLCache[T]) GetOrLoadWithTTL(ctx context.Context, key string, loader func(context.Context) (T, int64, time.Duration, error)) (T, error) {
	return c.getOrRefreshWithTTL(ctx, key, nil, func(ctx context.Context, _ T) (T, int64, time.Duration, error) {
		return loader(ctx)
	})
}

                                                                               
                                                                           
func (c *boundedTTLCache[T]) getOrRefresh(ctx context.Context, key string, ttl time.Duration, fresh func(T) bool, loader func(context.Context, T) (T, int64, error)) (T, error) {
	return c.getOrRefreshWithTTL(ctx, key, fresh, func(ctx context.Context, prev T) (T, int64, time.Duration, error) {
		v, w, err := loader(ctx, prev)
		return v, w, ttl, err
	})
}

func (c *boundedTTLCache[T]) getOrRefreshWithTTL(ctx context.Context, key string, fresh func(T) bool, loader func(context.Context, T) (T, int64, time.Duration, error)) (T, error) {
	var zero T
	if ctx == nil {
		ctx = context.Background()
	}

	var previous T
	c.mu.Lock()
	now := time.Now()
	if current := c.retainedLocked(key, now); current != nil {
		previous = current.value
		if fresh == nil || fresh(previous) {
			current.lastAccess = now
			c.mu.Unlock()
			c.hits.Add(1)
			return previous, nil
		}
	}
	c.misses.Add(1)
	if call, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		select {
		case <-call.done:
			return call.value, call.err
		case <-ctx.Done():
			return zero, ctx.Err()
		}
	}
	if len(c.inflight) >= c.maxInflight {
		c.mu.Unlock()
		return zero, errExplorerCacheBusy
	}
	call := &boundedCacheLoad[T]{done: make(chan struct{})}
	c.inflight[key] = call
	c.mu.Unlock()

	                                                                          
	                                                                          
	                                                                          
	                                                          
	go func() {
		value, weight, entryTTL, err := loader(ctx, previous)
		if weight < 1 {
			weight = 1
		}

		c.mu.Lock()
		if err == nil && !call.stale {
			if old := c.entries[key]; old != nil {
				delete(c.entries, key)
				c.usedBytes -= old.bytes
			}
			if entryTTL > 0 && weight <= c.maxBytes {
				now := time.Now()
				c.purgeExpiredLocked(now)
				c.evictForLocked(weight)
				if len(c.entries) < c.maxEntries && c.usedBytes+weight <= c.maxBytes {
					c.entries[key] = &boundedCacheEntry[T]{
						value:      value,
						expiresAt:  now.Add(entryTTL),
						lastAccess: now,
						bytes:      weight,
					}
					c.usedBytes += weight
				}
			}
		}
		call.value = value
		call.err = err
		if c.inflight[key] == call {
			delete(c.inflight, key)
		}
		close(call.done)
		c.mu.Unlock()
	}()

	select {
	case <-call.done:
		return call.value, call.err
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

func (c *boundedTTLCache[T]) purgeExpiredLocked(now time.Time) {
	for key, entry := range c.entries {
		if !now.Before(entry.expiresAt) {
			delete(c.entries, key)
			c.usedBytes -= entry.bytes
		}
	}
}

func (c *boundedTTLCache[T]) evictForLocked(incoming int64) {
	for len(c.entries) >= c.maxEntries || c.usedBytes+incoming > c.maxBytes {
		var oldestKey string
		var oldest time.Time
		for key, entry := range c.entries {
			if oldestKey == "" || entry.lastAccess.Before(oldest) {
				oldestKey = key
				oldest = entry.lastAccess
			}
		}
		if oldestKey == "" {
			return
		}
		entry := c.entries[oldestKey]
		delete(c.entries, oldestKey)
		c.usedBytes -= entry.bytes
	}
}

func (c *boundedTTLCache[T]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.purgeExpiredLocked(time.Now())
	return len(c.entries)
}

func (c *boundedTTLCache[T]) Delete(key string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if entry := c.entries[key]; entry != nil {
		delete(c.entries, key)
		c.usedBytes -= entry.bytes
	}
	if call := c.inflight[key]; call != nil {
		call.stale = true
	}
	c.mu.Unlock()
}

func (c *boundedTTLCache[T]) Set(key string, value T, weight int64, ttl time.Duration) {
	if c == nil || ttl <= 0 {
		return
	}
	if weight < 1 {
		weight = 1
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if weight > c.maxBytes {
		return
	}
	if old := c.entries[key]; old != nil {
		delete(c.entries, key)
		c.usedBytes -= old.bytes
	}
	now := time.Now()
	c.purgeExpiredLocked(now)
	c.evictForLocked(weight)
	if len(c.entries) < c.maxEntries && c.usedBytes+weight <= c.maxBytes {
		c.entries[key] = &boundedCacheEntry[T]{
			value:      value,
			expiresAt:  now.Add(ttl),
			lastAccess: now,
			bytes:      weight,
		}
		c.usedBytes += weight
	}
}

func (c *boundedTTLCache[T]) DeleteFunc(match func(key string) bool) {
	if c == nil || match == nil {
		return
	}
	c.DeleteMatching(func(key string, _ T) bool { return match(key) }, match)
}

func (c *boundedTTLCache[T]) DeleteMatching(matchEntry func(key string, value T) bool, matchInflight func(key string) bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if matchEntry != nil {
		for key, entry := range c.entries {
			if matchEntry(key, entry.value) {
				delete(c.entries, key)
				c.usedBytes -= entry.bytes
			}
		}
	}
	if matchInflight != nil {
		for key, call := range c.inflight {
			if matchInflight(key) {
				call.stale = true
			}
		}
	}
	c.mu.Unlock()
}

func (c *boundedTTLCache[T]) Stats() boundedCacheStats {
	if c == nil {
		return boundedCacheStats{}
	}
	c.mu.Lock()
	entries, used, maxBytes, inflight := len(c.entries), c.usedBytes, c.maxBytes, len(c.inflight)
	c.mu.Unlock()
	return boundedCacheStats{
		Entries:   entries,
		UsedBytes: used,
		MaxBytes:  maxBytes,
		Inflight:  inflight,
		Hits:      c.hits.Load(),
		Misses:    c.misses.Load(),
	}
}
