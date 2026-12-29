# clock

The time, as something a test can control.

```go
import "github.com/AndreeJait/go-corekit/clock"
```

## Example

```go
c := clock.NewFake(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
s := memory.NewScheduler(memory.WithClock(c))
// ... add a daily job, run s in a goroutine ...

_ = c.WaitForTimers(ctx, 1)  // the scheduler is waiting for its tick
c.Advance(24 * time.Hour)    // the job runs now
```

`clock.Real()` is the clock for production and the default everywhere. [`retry`](retry.md)
(`Policy.Clock`), [`scheduler/memory`](scheduler.md) and `lock/memory` (`WithClock`) accept one.

`Advance` fires the timers that are due but does not wait for the code behind them, so wait for its
result as in any concurrent test.

## Or testing/synctest

Since Go 1.25 the standard `testing/synctest` package gives fake time to code that calls `time`
directly, with no `Clock` at all. Prefer it for tests of goroutines and timeouts that stay in memory.
Use a `Clock` when the test talks to something real (a database, a socket), or when the time is an
input of your code.
