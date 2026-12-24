# cache/redis

The [`cache`](cache.md) port on Redis, with [go-redis](https://github.com/redis/go-redis) v9.

```sh
go get github.com/AndreeJait/go-corekit/cache/redis
```

## Example

```go
client := goredis.NewClient(&goredis.Options{Addr: cfg.RedisAddr}) // or ParseURL, Sentinel, Cluster
a.OnStop("redis", func(context.Context) error { return client.Close() })

var c cache.Cache = redis.New(client, redis.WithPrefix("orders:"))
checks.Add("redis", redis.Check(client))
```

`New` takes any `goredis.UniversalClient`. You own the client: create and close it in `main.go`,
and share it with other Redis adapters.

## Behaviour

Passes the shared [cache suite](testing-adapters.md), so it behaves like the in-memory cache:

- `ttl <= 0` never expires (a negative TTL does **not** mean Redis `KEEPTTL`).
- TTLs have millisecond precision.
- `WithPrefix` puts a prefix in front of every key, so several caches can share one database.
- Connection errors are returned wrapped (`redis cache: get <key>: ...`), never as `ErrNotFound`.

## Tracing

`New` takes your Redis client, so tracing goes on the client: one
[redisotel](https://github.com/redis/go-redis/tree/master/extra/redisotel) hook traces the cache, the
idempotency store, Redis streams and the scheduler lock together. Pass
`otelkit.ChildSpansOnly(otel.GetTracerProvider())` as its tracer provider, so background polls don't
start traces. See [otel](otel.md#databases-and-redis).
