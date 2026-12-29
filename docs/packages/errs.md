# errs

Give application errors a **kind**, so transports pick the right status code and business code
never imports `net/http`.

```go
import "github.com/AndreeJait/go-corekit/errs"
```

## Example

```go
// In the service:
if order == nil {
    return errs.Newf(errs.NotFound, "order %s not found", id)
}
if err := repo.Save(ctx, o); err != nil {
    return errs.Wrap(err, errs.Unavailable, "cannot save order") // keeps the cause for logs
}

// Anywhere above, after any fmt.Errorf("...: %w", err):
errors.Is(err, errs.NotFound) // true
errs.KindOf(err)              // errs.NotFound
errs.HTTPStatus(err)          // 404
errs.Message(err)             // "order 42 not found": safe for clients
```

## Kinds

| Kind | HTTP | Use for |
|---|---|---|
| `Internal` (zero value) | 500 | bugs, unexpected failures |
| `Invalid` | 400 | wrong input |
| `NotFound` | 404 | missing resource |
| `Conflict` | 409 | duplicate, version mismatch |
| `Unauthorized` | 401 | not logged in |
| `Forbidden` | 403 | logged in, not allowed |
| `Unavailable` | 503 | dependency down or too slow |
| `RateLimited` | 429 | too many requests from this caller |

## Fields

An `Invalid` error can say which input fields are wrong: `errs.Fields(err)` returns the list, and
[httpx](httpx.md#errors) and [rpc/connect](rpc-connect.md) send it to the client. The
[validate](validate.md) package fills it.

Rules:

- An error without a kind is `Internal`; `context.DeadlineExceeded` is `Unavailable`.
- If an error is wrapped twice with different kinds, the **outer** kind wins.
- `errs.Message` never shows the text of `Internal` errors to clients; it returns `"internal error"`.
- `Kind.String()` (`not_found`, `invalid`...) is stable and used as the error `code` in API responses.
