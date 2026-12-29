# resilience

A circuit breaker and a bulkhead. Standard library only ([why](../adr/0003-stdlib-config-and-breaker.md)).

```go
import "github.com/AndreeJait/go-corekit/resilience"
```

## Example

```go
b := resilience.NewBreaker(resilience.BreakerSettings{
    FailureThreshold: 5,
    OpenTimeout:      30 * time.Second,
    IsFailure: func(err error) bool {
        // the caller's mistakes must not open the breaker
        return err != nil && errs.KindOf(err) != errs.Invalid
    },
})

err := b.Do(func() error { return payments.Charge(ctx, req) })
if errors.Is(err, resilience.ErrOpen) {
    // fail fast: payments is down
}
```

## States

```mermaid
stateDiagram-v2
    Closed --> Open: FailureThreshold failures in a row
    Open --> HalfOpen: after OpenTimeout
    HalfOpen --> Closed: HalfOpenMax successes
    HalfOpen --> Open: one failure
```

| Setting | Default |
|---|---|
| `FailureThreshold` | 5 failures in a row |
| `OpenTimeout` | 30 s |
| `HalfOpenMax` | 1 trial call at a time (and successes needed to close) |
| `IsFailure` | every non-nil error |
| `OnStateChange` | none. Use it for logs or metrics |

When the breaker is open, `Do` returns `ErrOpen` without calling the function. A panic counts as a
failure and is passed on. A call that started in an earlier state does not change the counts of the
current state.

## Bulkhead

Limits how many calls run at the same time, so one slow dependency cannot use up the whole service.

```go
reports := resilience.NewBulkhead(20, 100*time.Millisecond) // 20 at once, wait up to 100 ms

err := reports.Do(ctx, func(ctx context.Context) error { return client.Build(ctx, id) })
if errors.Is(err, resilience.ErrFull) {
    // no room: an errs.Unavailable error, so handlers answer 503
}
```

Use one per dependency. With `0` as the wait, a call that finds no room fails at once. `Running()`
gives the current number of calls for a gauge. To use both, put the bulkhead outside the breaker, so
rejected calls do not count as failures of the dependency.
