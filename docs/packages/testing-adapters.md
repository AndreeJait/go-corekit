# Testing adapters

Every port ships with a **shared test suite**. Each adapter runs the same suite, so swapping Redis for
the in-memory cache, or Kafka for NATS, does not change behaviour.

| Port | Suite | Call |
|---|---|---|
| `cache.Cache` | `cache/cachetest` | `cachetest.Run(t, newCache)` |
| `pubsub.Publisher` + `Subscriber` | `pubsub/pubsubtest` | `pubsubtest.Run(t, newPair)` |
| `lock.Locker` | `lock/locktest` | `locktest.Run(t, newLocker)` |
| `ratelimit.Limiter` | `ratelimit/ratelimittest` | `ratelimittest.Run(t, newLimiter)` |
| `scheduler.Scheduler` | `scheduler/schedulertest` | `schedulertest.RunScheduler(t, newScheduler, newLocker)` |
| `idempotency.Store` | `idempotency/idempotencytest` | `idempotencytest.Run(t, newStore)` |
| `outbox.Store` | `outbox/outboxtest` | `outboxtest.Run(t, newStoreAndTxManager)` |
| HTTP server (net/http, Gin, Echo) | `httpx/httpxtest` | `httpxtest.Run(t, newHandler)` |

## Example

```go
package redis_test

func TestSuite(t *testing.T) {
    client := startRedis(t) // testcontainers-go
    cachetest.Run(t, func(t *testing.T) cache.Cache {
        return redis.New(client)
    })
}
```

Adapter modules start real servers with [testcontainers-go](https://golang.testcontainers.org/), so
their tests need Docker. `go test -short ./...` skips them.

The factory is called once per sub-test. Sub-tests run in parallel and use random keys, topics and
job names, so they can share one server. Suites use real time (short TTLs of about 300 ms), so each
takes one to a few seconds.

The `pubsubtest` suite publishes **before** it subscribes, on a new topic each time: subscribers must
read a new topic from its start.

`httpxtest` checks that an HTTP framework answers like plain `net/http` with [httpx](httpx.md):
`errs` kinds → status and JSON body, panic → `500`, request id, access log, timeout, JSON decoding,
flushing and unknown routes. The factory mounts the suite's routes with the framework's own handler
type and wraps them in the middleware set.

Your own adapters for these ports can run the suites too.
