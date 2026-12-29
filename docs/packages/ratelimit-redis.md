# ratelimit/redis

A [`ratelimit.Limiter`](ratelimit.md) on Redis, with [go-redis](https://github.com/redis/go-redis) v9:
all instances of a service share one limit per key.

```sh
go get github.com/AndreeJait/go-corekit/ratelimit/redis
```

## Example

```go
api := redis.New(client, ratelimit.PerMinute(600))
login := redis.New(client, ratelimit.PerMinute(5), redis.WithPrefix("ratelimit:login:"))
```

Two limiters with different limits need different prefixes, or they count the same requests. You own
the client.

## Behaviour

Passes the shared [rate limit suite](testing-adapters.md).

- One round trip per request: a Lua script with the clock of the Redis server, so clock differences
  between instances do not matter.
- One small key per client, which expires when the client's burst is full again.
- A Redis error is returned, never counted as "over the limit".

Measured with 3 instances sending 300 req/s in total against a limit of 100 req/s for 30 s: 3,009
allowed (+0.3%). The script takes about 0.1 ms in Redis. On the test laptop the call took 0.45 ms at
the median and 1.45 ms at p99, where a bare `PING` took 0.36 and 1.21 ms: what a request pays is
mostly the network path to Redis.
