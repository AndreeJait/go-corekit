# scheduler

The **port** for scheduled jobs and distributed locks, plus an in-process scheduler and lock.

```go
import (
    "github.com/AndreeJait/go-corekit/scheduler"        // port, schedules
    "github.com/AndreeJait/go-corekit/scheduler/memory" // in-process scheduler and lock
)
```

## Example

```go
s := memory.NewScheduler(memory.WithLogger(log), memory.WithLocker(redisLocker))
_ = s.Add(scheduler.Job{
    Name:     "expire-carts",
    Schedule: scheduler.Every(time.Minute),
    Run:      svc.ExpireCarts,
})
_ = s.Add(scheduler.Job{
    Name:     "daily-report",
    Schedule: scheduler.MustCron("CRON_TZ=Asia/Jakarta 0 6 * * *"),
    Run:      svc.SendDailyReport,
})
a.Add("scheduler", s) // it is an app component
```

## Schedules

- `scheduler.Every(d)`: ticks aligned to multiples of `d` since the Unix epoch. `Every(time.Minute)`
  runs at second 0 of every minute, on every instance.
- `scheduler.Cron(expr)`: standard 5 fields (minute hour day-of-month month day-of-week), with `*`,
  `a-b`, `a,b`, `*/n`, `a-b/n`. Sunday is 0 or 7. If both day fields are set, either may match (as in
  cron). Prefix `CRON_TZ=<zone>` for a time zone; otherwise local time. Names (`MON`) and `@daily`
  are not supported.

## Behaviour (all schedulers)

- A job never overlaps itself: a tick that comes while it is still running is skipped.
- A job error or panic is logged; the job keeps its schedule.
- When `ctx` is canceled, running jobs get a canceled context and `Run` waits for them, then returns `nil`.

## Running on several instances

Give every instance the same [`lock.Locker`](lock.md): [Redis](scheduler-redis.md) or
[Postgres](lock-postgres.md). Before each tick, the scheduler takes the lock
`scheduler:<job>:<tick in unix ms>` until the next tick; only the instance that gets it runs the job.
Because ticks are aligned, all instances agree on the key.

```go
memory.NewScheduler(memory.WithLocker(redis.New(client)))
```

`scheduler.Locker`, `Lock` and `ErrLocked` are now names for the ones in [`lock`](lock.md). They stay
for one minor version; use `lock` in new code.

A lock is never released by someone who no longer owns it: after it expires and another instance
takes it, the old `Unlock` does nothing.

Adapters: `scheduler/memory` (here: the scheduler, and a lock for tests) ·
[`scheduler/redis`](scheduler-redis.md) and [`lock/postgres`](lock-postgres.md) (the lock for several
instances, own modules). `memory.WithClock` takes a [fake clock](clock.md) for tests.

There is no gocron adapter: gocron v2 locks by job name and unlocks right after the run, so with
instances that start at different moments a job runs on every instance each tick (tested: 15 runs
for 5 ticks on 3 instances). If you use gocron directly, do not rely on its `WithDistributedLocker`
alone.

## Tracing and metrics

Wrap jobs with `otelkit.Job` and the locker with `otelkit.Locker` from the [otel](otel.md#scheduler-jobs)
module: each run gets a span, and `corekit.job.duration` counts runs by job and outcome (`ok`,
`error`, `skipped`).
