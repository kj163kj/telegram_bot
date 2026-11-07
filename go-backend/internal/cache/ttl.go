package cache

import (
	"strconv"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

type entry[V any] struct {
	value     V
	expiresAt time.Time
}

type TTL[K comparable, V any] struct {
	mu       sync.RWMutex
	ttl      time.Duration
	entries  map[K]entry[V]
	loads    map[K]uint64
	nextLoad uint64
	group    singleflight.Group
}

func NewTTL[K comparable, V any](ttl time.Duration) *TTL[K, V] {
	return &TTL[K, V]{ttl: ttl, entries: make(map[K]entry[V]), loads: make(map[K]uint64)}
}

func (c *TTL[K, V]) Get(key K) (V, bool) {
	c.mu.RLock()
	item, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok {
		var zero V
		return zero, false
	}
	if time.Now().After(item.expiresAt) {
		c.mu.Lock()
		if current, exists := c.entries[key]; exists && current.expiresAt.Equal(item.expiresAt) {
			delete(c.entries, key)
		}
		c.mu.Unlock()
		var zero V
		return zero, false
	}
	return item.value, true
}

func (c *TTL[K, V]) Set(key K, value V) {
	c.mu.Lock()
	delete(c.loads, key)
	c.entries[key] = entry[V]{value: value, expiresAt: time.Now().Add(c.ttl)}
	c.mu.Unlock()
}

func (c *TTL[K, V]) Delete(key K) {
	c.mu.Lock()
	delete(c.entries, key)
	delete(c.loads, key)
	c.mu.Unlock()
}

func (c *TTL[K, V]) Clear() {
	c.mu.Lock()
	c.entries = make(map[K]entry[V])
	c.loads = make(map[K]uint64)
	c.mu.Unlock()
}

func (c *TTL[K, V]) PruneExpired() int {
	now := time.Now()
	removed := 0
	c.mu.Lock()
	for key, item := range c.entries {
		if now.After(item.expiresAt) {
			delete(c.entries, key)
			removed++
		}
	}
	c.mu.Unlock()
	return removed
}

type loadResult[V any] struct {
	value       V
	invalidated bool
}

func (c *TTL[K, V]) Load(key K, loader func() (V, error)) (V, error) {
	for {
		if value, ok := c.Get(key); ok {
			return value, nil
		}
		c.mu.Lock()
		id, exists := c.loads[key]
		if !exists {
			c.nextLoad++
			id = c.nextLoad
			c.loads[key] = id
		}
		c.mu.Unlock()

		// Invalidation removes the active ID. A subsequent caller gets a new
		// singleflight key and never waits for the obsolete loader.
		result, err, _ := c.group.Do(strconv.FormatUint(id, 10), func() (any, error) {
			defer c.finishLoad(key, id)
			c.mu.RLock()
			current := c.loads[key] == id
			item, cached := c.entries[key]
			c.mu.RUnlock()
			if !current {
				return loadResult[V]{invalidated: true}, nil
			}
			if cached && !time.Now().After(item.expiresAt) {
				return loadResult[V]{value: item.value}, nil
			}

			value, err := loader()
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.loads[key] != id {
				return loadResult[V]{invalidated: true}, nil
			}
			if err == nil {
				c.entries[key] = entry[V]{value: value, expiresAt: time.Now().Add(c.ttl)}
			}
			return loadResult[V]{value: value}, err
		})
		if err != nil {
			var zero V
			return zero, err
		}
		loaded := result.(loadResult[V])
		if !loaded.invalidated {
			return loaded.value, nil
		}
	}
}

func (c *TTL[K, V]) finishLoad(key K, id uint64) {
	c.mu.Lock()
	if c.loads[key] == id {
		delete(c.loads, key)
	}
	c.mu.Unlock()
}
