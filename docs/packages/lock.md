# lock

The **port** for locks that expire, shared by all instances of a service, plus an in-process lock.

```go
import "github.com/AndreeJait/go-corekit/lock"
```

## Example

```go
l, err := locker.Lock(ctx, "import:customers", 5*time.Minute)
if errors.Is(err, lock.ErrLocked) {
    return nil // another instance is on it
}
if err != nil {
    return err
}
defer l.Unlock(context.WithoutCancel(ctx)) // also when ctx was canceled
```

`Lock` does not wait. The ttl is the longest the lock lives if nobody unlocks it, so make it longer
than the work takes.

## Adapters

| Adapter | Use when |
|---|---|
| `lock/memory` | one process, tests |
| [`scheduler/redis`](scheduler-redis.md) | you have Redis |
| [`lock/postgres`](lock-postgres.md) | you have Postgres and no Redis |

All pass `lock/locktest` ([Testing adapters](testing-adapters.md)). The
[scheduler](scheduler.md) uses the same port to run each tick once.

A lock can end before the work does (its time is up, or the server restarts), so two holders can
overlap for a moment. Use locks to avoid double work, and make the work safe to run twice.
