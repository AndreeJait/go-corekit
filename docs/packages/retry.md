# retry

Call a function again when it fails, with exponential backoff and jitter.

```go
import "github.com/AndreeJait/go-corekit/retry"
```

## Example

```go
err := retry.Do(ctx, retry.Policy{MaxAttempts: 5, InitialDelay: 200 * time.Millisecond, Jitter: 0.2},
    func(ctx context.Context) error {
        resp, err := client.Send(ctx, req)
        if err != nil {
            return err // retried
        }
        if resp.StatusCode == http.StatusBadRequest {
            return retry.Permanent(errBadRequest) // not retried
        }
        return nil
    })
```

## Policy

| Field | Default | Meaning |
|---|---|---|
| `MaxAttempts` | 3 | Total calls, including the first |
| `InitialDelay` | 100 ms | Wait before the second call |
| `Multiplier` | 2 | Wait grows by this after each failure |
| `MaxDelay` | 10 s | Cap for every wait |
| `Jitter` | 0 | 0–1. 0.2 = each wait is 80–100% of the computed one |
| `RetryIf` | retry all | Choose which errors are retried |
| `Clock` | real | A [fake clock](clock.md) for tests |

## Never retried

- Errors wrapped with `retry.Permanent(err)`, even after more wrapping.
- `context.Canceled` and `context.DeadlineExceeded` returned by the function.
- Anything `RetryIf` returns `false` for.

When `ctx` ends during a wait, `Do` returns at once. The error matches both `ctx.Err()` and the last
error of the function with `errors.Is`.
