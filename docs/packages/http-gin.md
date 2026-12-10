# http/gin

Run a [Gin](https://github.com/gin-gonic/gin) engine with the same conventions as plain `net/http`
with [httpx](httpx.md): same middleware, same JSON error body, same status for each
[errs](errs.md) kind.

```sh
go get github.com/AndreeJait/go-corekit/http/gin
```

The package is named `gin` like Gin itself, so import it under another name:

```go
import ginkit "github.com/AndreeJait/go-corekit/http/gin"
```

## Example

```go
createOrder := func(c *gin.Context) error {
    var in CreateOrderRequest
    if err := ginkit.DecodeJSON(c, &in); err != nil {
        return err // 400 with a clear message
    }
    order, err := svc.Create(c, in) // *gin.Context is a context.Context with the request id
    if err != nil {
        return err // status from the errs kind
    }
    c.JSON(http.StatusCreated, order)
    return nil
}

e := ginkit.New()
e.POST("/orders", ginkit.Handle(createOrder))

a.Add("http", ginkit.NewServer(":8080", e,
    httpx.RequestID(),
    httpx.AccessLog(log),
    httpx.Recover(log),
    httpx.Timeout(10*time.Second),
))
```

## What it gives you

| Function | What it does |
|---|---|
| `New()` | `gin.New()` without Gin's logger and recovery (httpx does both), `ContextWithFallback` on, unknown routes → `404` JSON |
| `NewServer(addr, e, mws...)` | `httpx.NewServer` with the engine wrapped in the middleware: an [app](app.md) component with graceful shutdown |
| `Handle(fn)` | Handlers that return an error; the error is written with `WriteError` |
| `WriteError(c, err)` | Same body and status as `httpx.WriteError`, then `c.Abort()`. If the response already started, the error is only logged |
| `DecodeJSON(c, dst)` | `httpx.DecodeJSON`: one JSON value, at most 1 MiB, `errs.Invalid` on failure |
| `Timeout(d)` | Per route group timeout, for groups that need a different limit than the server's |

The middleware wraps the whole engine, because a Gin engine is an `http.Handler`. So request ids,
access log lines and panic answers are exactly the same as with `net/http`, and switching between
the two only changes the routing code.

Gin's mode (debug or release) is global: call `gin.SetMode(gin.ReleaseMode)` in `main.go`.

## Tested

The module passes the shared [`httpxtest` suite](testing-adapters.md), the same tests as plain
`net/http`, plus Gin-specific tests (statuses Gin writes late, route-group timeout, errors after the
response started).
