// Package redis implements the [cache.Cache] port on Redis with go-redis v9.
//
//	client := goredis.NewClient(&goredis.Options{Addr: "localhost:6379"})
//	var c cache.Cache = redis.New(client, redis.WithPrefix("orders:"))
//	checks.Add("redis", redis.Check(client))
//
// Any go-redis client works: single node, Sentinel (failover) or Cluster,
// through [goredis.UniversalClient]. The package does not own the client:
// close it yourself on shutdown.
package redis

import (
	"context"
	"errors"
	"fmt"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/AndreeJait/go-corekit/cache"
	"github.com/AndreeJait/go-corekit/health"
)

var _ cache.Cache = (*Cache)(nil)

// Cache is a [cache.Cache] on Redis. It is safe for concurrent use.
type Cache struct {
	client goredis.UniversalClient
	prefix string
}

// Option configures [New].
type Option func(*Cache)

// WithPrefix puts prefix in front of every key, so several caches can share
// one Redis database.
func WithPrefix(prefix string) Option { return func(c *Cache) { c.prefix = prefix } }

// New returns a Cache that stores keys in client.
func New(client goredis.UniversalClient, opts ...Option) *Cache {
	c := &Cache{client: client}
	for _, o := range opts {
		o(c)
	}
	return c
}

// Get implements [cache.Cache].
func (c *Cache) Get(ctx context.Context, key string) ([]byte, error) {
	v, err := c.client.Get(ctx, c.prefix+key).Bytes()
	if errors.Is(err, goredis.Nil) {
		return nil, cache.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("redis cache: get %s: %w", key, err)
	}
	return v, nil
}

// Set implements [cache.Cache]. Redis keeps TTLs with millisecond precision.
func (c *Cache) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if ttl < 0 {
		ttl = 0 // go-redis reads -1 as KEEPTTL; the port says ttl <= 0 never expires
	}
	if err := c.client.Set(ctx, c.prefix+key, value, ttl).Err(); err != nil {
		return fmt.Errorf("redis cache: set %s: %w", key, err)
	}
	return nil
}

// Delete implements [cache.Cache].
func (c *Cache) Delete(ctx context.Context, key string) error {
	if err := c.client.Del(ctx, c.prefix+key).Err(); err != nil {
		return fmt.Errorf("redis cache: delete %s: %w", key, err)
	}
	return nil
}

// Check returns a health check that pings client.
func Check(client goredis.UniversalClient) health.CheckFunc {
	return func(ctx context.Context) error { return client.Ping(ctx).Err() }
}
