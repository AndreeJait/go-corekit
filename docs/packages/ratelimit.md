# ratelimit

The **port** for limiting how often a client, user or key may do something, plus an in-process
limiter.

```go
import (
    "github.com/AndreeJait/go-corekit/ratelimit"        // port, limits
    "github.com/AndreeJait/go-corekit/ratelimit/memory" // counts in this process
)
```

## Example

```go
limiter := memory.New(ratelimit.PerMinute(60).WithBurst(10))

h := httpx.Chain(api, httpx.RateLimit(limiter)) // by client IP
h = httpx.Chain(api, httpx.RateLimit(limiter,   // or by API key
    httpx.RateLimitBy(func(r *http.Request) string { return r.Header.Get("X-API-Key") })))
```

Over the limit, the client gets `429` with `Retry-After` (seconds). Every answer has
`RateLimit-Limit`, `RateLimit-Remaining` and `RateLimit-Reset`. Behind a load balancer, read
[Client IP behind a proxy](httpx.md#client-ip-behind-a-proxy) first. For RPC see
[rpc/connect](rpc-connect.md#rate-limits-and-tokens).

## Several instances

`ratelimit/memory` counts in one process: with three instances a client gets three times the limit.
[`ratelimit/redis`](ratelimit-redis.md) shares one limit between all of them.

## How it counts

GCRA: a key may use `Burst` requests at once and gets them back one by one, every `Per/Rate`. There
is no window whose edge lets a client send twice the limit. `PerMinute(60)` means a burst of 60, then
one per second. A refused request does not count.

If the limiter fails (Redis is down), requests go through and the error is logged, so the limiter is
not a new way for the service to be down. `httpx.RateLimitFailClosed()` answers 503 instead.
