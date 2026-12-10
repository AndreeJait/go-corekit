# scheduler/redis

A [`scheduler.Locker`](scheduler.md) on Redis, with [go-redis](https://github.com/redis/go-redis)
v9: when several instances of a service run the same scheduler, each tick runs on one of them.

```sh
go get github.com/AndreeJait/go-corekit/scheduler/redis
```

## Example

```go
client := goredis.NewClient(&goredis.Options{Addr: cfg.RedisAddr}) // or ParseURL, Sentinel, Cluster
a.OnStop("redis", func(context.Context) error { return client.Close() })

s := memory.NewScheduler(memory.WithLogger(log), memory.WithLocker(redis.New(client)))
_ = s.Add(scheduler.Job{Name: "expire-carts", Schedule: scheduler.Every(time.Minute), Run: svc.ExpireCarts})
a.Add("scheduler", s)
```

`New` takes any `goredis.UniversalClient`. You own the client: create and close it in `main.go`, and
share it with other Redis adapters.

## Behaviour

Passes the shared [locker and scheduler suites](testing-adapters.md), with every scheduler on its own
Redis client (like separate instances), plus a test where two instances that start 70 ms apart run
a job once per tick.

- `Lock` is `SET key token NX PX ttl` with a random token; a held key returns `scheduler.ErrLocked`.
  A Redis error is returned wrapped, never as `ErrLocked`, so the scheduler logs it.
- `Unlock` deletes the key only if it still holds the token (Lua script). An instance whose lock
  expired never frees a lock another instance has taken since.
- The scheduler's keys are `scheduler:<job>:<tick in unix ms>`. `WithPrefix("orders:")` puts a prefix
  in front, for services that share a Redis database and have jobs with the same names.
- Redis replication is asynchronous: if the primary fails right after a lock is taken, the new
  primary may not have it, and that tick can run twice. Make jobs safe to run twice.
