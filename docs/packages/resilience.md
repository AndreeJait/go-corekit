# resilience

A circuit breaker. Standard library only ([why](../adr/0003-stdlib-config-and-breaker.md)).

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
