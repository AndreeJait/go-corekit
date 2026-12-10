# http/echo

Run an [Echo](https://echo.labstack.com/) v5 server with the same conventions as plain `net/http`
with [httpx](httpx.md): same middleware, same JSON error body, same status for each
[errs](errs.md) kind.

```sh
go get github.com/AndreeJait/go-corekit/http/echo
```

The package is named `echo` like Echo itself, so import it under another name:

```go
import echokit "github.com/AndreeJait/go-corekit/http/echo"
```

## Example

```go
createOrder := func(c *echo.Context) error {
    var in CreateOrderRequest
    if err := echokit.DecodeJSON(c, &in); err != nil {
        return err // 400 with a clear message
    }
    order, err := svc.Create(c.Request().Context(), in)
    if err != nil {
        return err // status from the errs kind
    }
    return c.JSON(http.StatusCreated, order)
}

e := echokit.New()
e.POST("/orders", createOrder)

a.Add("http", echokit.NewServer(":8080", e,
    httpx.RequestID(),
    httpx.AccessLog(log),
    httpx.Recover(log),
    httpx.Timeout(10*time.Second),
))
```

## What it gives you

| Function | What it does |
|---|---|
| `New()` | `echo.New()` with `ErrorHandler` and `slog.Default()` as Echo's logger |
| `NewServer(addr, e, mws...)` | `httpx.NewServer` with the server wrapped in the middleware: an [app](app.md) component with graceful shutdown |
| `ErrorHandler` | Writes returned errors (see below) |
| `DecodeJSON(c, dst)` | `httpx.DecodeJSON`: one JSON value, at most 1 MiB, `errs.Invalid` on failure |
| `Timeout(d)` | Per route group timeout, for groups that need a different limit than the server's |

Do not add Echo's logger or recover middleware: `httpx.AccessLog` and `httpx.Recover` do that, the
same way for every framework.

## Errors

`ErrorHandler` writes the same body as `httpx.WriteError`:

```json
{"error":{"code":"not_found","message":"route not found","request_id":"..."}}
```

- An error with an [errs](errs.md) kind, or a plain error, is written exactly like `httpx.WriteError`
  (plain errors are `500` with the message `internal error`). An errs kind wins over an Echo status
  in the same chain.
- Echo's own errors keep their status: unknown route → `404 not_found`, wrong method →
  `405 method_not_allowed`, bind error → `400 invalid`, `echo.NewHTTPError(418, "no coffee")` →
  `418 i'm_a_teapot`. Statuses with an errs kind use its code; others use the status text in
  snake_case.
- If the response already started, the error is only logged with `slog.Default()`.

## Tested

The module passes the shared [`httpxtest` suite](testing-adapters.md), the same tests as plain
`net/http`, plus Echo-specific tests (Echo error statuses, route-group timeout, errors after the
response started).
