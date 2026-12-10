# idempotency

Run an operation **once per key**, even when the same request or message arrives several times.

```go
import (
    "github.com/AndreeJait/go-corekit/idempotency"        // port and Do
    "github.com/AndreeJait/go-corekit/idempotency/memory" // in-memory store
)
```

## Example

```go
store := memory.New() // Postgres or Redis store in production

res, err := idempotency.Do(ctx, store, "payment:"+req.IdempotencyKey, 24*time.Hour,
    func(ctx context.Context) ([]byte, error) {
        p, err := svc.Charge(ctx, req)
        if err != nil {
            return nil, err
        }
        return json.Marshal(p)
    })
if errors.Is(err, idempotency.ErrInProgress) {
    // the same key is running right now: answer 409 or retry later
}
```

## Behaviour

| Call | Result |
|---|---|
| First call with a key | `fn` runs; on success its result is stored for `ttl` |
| Same key after a success | `fn` does **not** run; the stored result is returned |
| Same key while the first call runs | `ErrInProgress` |
| `fn` failed | the key is released, so the next call runs `fn` again |
| Process died while `fn` ran | the key is free again after `ttl` |

## Store port

```go
type Store interface {
    Claim(ctx context.Context, key string, ttl time.Duration) (rec Record, claimed bool, err error)
    Complete(ctx context.Context, key string, result []byte, ttl time.Duration) error
    Release(ctx context.Context, key string) error
}
```

`Claim` must be atomic: of many calls at once, exactly one wins.

Adapters: `idempotency/memory` (here) · [Postgres and Redis stores](idempotency-stores.md) (own modules).
