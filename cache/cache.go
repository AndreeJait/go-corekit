// Package cache is the cache port: a key-value store with expiry.
//
// Business code depends on [Cache]; main.go picks an adapter, such as
// cache/memory (in this module, for tests and single instances) or
// cache/redis (its own module). Every adapter passes the shared suite in
// cache/cachetest.
package cache

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by [Cache.Get] when the key is missing or expired.
var ErrNotFound = errors.New("cache: not found")

// Cache stores byte values by key. Implementations are safe for concurrent use.
type Cache interface {
	// Get returns the value for key, or ErrNotFound.
	Get(ctx context.Context, key string) ([]byte, error)
	// Set stores value under key. The value expires after ttl; ttl <= 0
	// means it never expires. Set overwrites an existing value and its ttl.
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	// Delete removes key. Deleting a missing key is not an error.
	Delete(ctx context.Context, key string) error
}
