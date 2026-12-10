# cache

The cache **port**, plus an in-memory adapter.

```go
import (
    "github.com/AndreeJait/go-corekit/cache"        // port
    "github.com/AndreeJait/go-corekit/cache/memory" // in-memory adapter
)
```

## Port

```go
type Cache interface {
    Get(ctx context.Context, key string) ([]byte, error)          // cache.ErrNotFound on miss
    Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
    Delete(ctx context.Context, key string) error                 // missing key is not an error
}
```

## Example

```go
var c cache.Cache = memory.New() // or the Redis adapter, in main.go

_ = c.Set(ctx, "user:1", data, 10*time.Minute)
v, err := c.Get(ctx, "user:1")
if errors.Is(err, cache.ErrNotFound) {
    // load from the database
}
```

## Behaviour (all adapters)

- `ttl <= 0` means no expiry. `Set` replaces the value **and** its TTL.
- Values are copied: changing your slice after `Set`, or the result of `Get`, changes nothing stored.
- An empty value is a hit, not a miss.

## In-memory adapter

For tests and single-instance services. Expired keys are removed on read and by a sweep every 1024
`Set` calls. Data is lost on restart.

Adapters: `cache/memory` (here) · [`cache/redis`](cache-redis.md) (own module).
