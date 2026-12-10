// Package memory is an in-memory [cache.Cache] for tests and single-instance
// services. Values are copied in and out, so callers can reuse their slices.
//
// Expired entries are removed when read, and by a sweep of all keys every
// 1024 calls to Set, so memory does not grow without bound.
package memory

import (
	"context"
	"sync"
	"time"

	"github.com/AndreeJait/go-corekit/cache"
)

var _ cache.Cache = (*Cache)(nil)

type entry struct {
	value     []byte
	expiresAt time.Time // zero: never
}

func (e entry) expired(now time.Time) bool {
	return !e.expiresAt.IsZero() && !now.Before(e.expiresAt)
}

// Cache is an in-memory cache. The zero value is not usable; call [New].
type Cache struct {
	mu   sync.Mutex
	data map[string]entry
	sets int
}

// New returns an empty Cache.
func New() *Cache {
	return &Cache{data: map[string]entry{}}
}

const sweepEvery = 1024

// Get implements [cache.Cache].
func (c *Cache) Get(_ context.Context, key string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.data[key]
	if !ok {
		return nil, cache.ErrNotFound
	}
	if e.expired(time.Now()) {
		delete(c.data, key)
		return nil, cache.ErrNotFound
	}
	return clone(e.value), nil
}

// Set implements [cache.Cache].
func (c *Cache) Set(_ context.Context, key string, value []byte, ttl time.Duration) error {
	e := entry{value: clone(value)}
	now := time.Now()
	if ttl > 0 {
		e.expiresAt = now.Add(ttl)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data[key] = e
	c.sets++
	if c.sets%sweepEvery == 0 {
		for k, e := range c.data {
			if e.expired(now) {
				delete(c.data, k)
			}
		}
	}
	return nil
}

// Delete implements [cache.Cache].
func (c *Cache) Delete(_ context.Context, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.data, key)
	return nil
}

// Len returns the number of stored entries, including expired ones not yet removed.
func (c *Cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.data)
}

func clone(b []byte) []byte {
	if b == nil {
		return []byte{}
	}
	return append([]byte(nil), b...)
}
