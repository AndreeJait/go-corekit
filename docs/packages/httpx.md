# httpx

Run a `net/http` server as an [app](app.md) component, with a small middleware set and JSON/error
helpers that use [errs](errs.md).

```go
import "github.com/AndreeJait/go-corekit/httpx"
```

## Example

```go
create := func(w http.ResponseWriter, r *http.Request) error {
    var in CreateOrderRequest
    if err := httpx.DecodeJSON(r, &in); err != nil {
        return err // 400 with a clear message
    }
    order, err := svc.Create(r.Context(), in)
    if err != nil {
        return err // status from the errs kind
    }
    httpx.WriteJSON(w, http.StatusCreated, order)
    return nil
}

mux := http.NewServeMux()
mux.Handle("POST /orders", httpx.Handle(create))

h := httpx.Chain(mux,
    httpx.RequestID(),
    httpx.AccessLog(log),
    httpx.Recover(log),
    httpx.Timeout(10*time.Second),
)
a.Add("http", httpx.NewServer(":8080", h))
```

## Server

`httpx.NewServer(addr, h)` sets safe timeouts (read header 5 s, read 30 s, write 60 s, idle 120 s);
change `srv.HTTP` fields before running to adjust them. On stop it calls `Shutdown`, so in-flight
requests finish within the app's stop timeout. `srv.Serve(ctx, ln)` serves on an existing listener.

## Middleware

| Middleware | What it does |
|---|---|
| `RequestID()` | Reads `X-Request-ID` or makes a random one; puts it in the context (logs include it) and on the response |
| `AccessLog(log)` | One log line per request: method, path, status, bytes, duration. 5xx = error, 4xx = warn |
| `Recover(log)` | Panic → logged with stack, `500` response. `http.ErrAbortHandler` is passed on |
| `Timeout(d)` | Request context expires after `d`. Does not buffer, so streaming works. Handlers must respect `ctx` |

| `CORS(cfg)` | Lets web pages on `cfg.AllowedOrigins` call the API; answers preflights itself (204, or 403) |
| `SecureHeaders()` | `nosniff`, no frames, no referrer, and HSTS on TLS |
| `RateLimit(l)` | `429` over the limit of a [ratelimit](ratelimit.md) limiter, by client IP |
| `Authenticate(v)` | `401` without a good bearer token; puts the [auth](auth.md) claims in the context |

`Chain(h, A, B, C)` runs A first. The recommended order is `RequestID`, `AccessLog`, `Recover`,
`SecureHeaders`, `CORS`, `RateLimit`, `Authenticate`, `Timeout`. `CORS` goes before `Authenticate`,
because browsers send preflights without a token.

### CORS

```go
httpx.CORS(httpx.CORSConfig{AllowedOrigins: []string{"https://app.example.com"}})
```

Origins are exact (`scheme://host[:port]`) or `"*"`. A wrong origin, or `"*"` with
`AllowCredentials`, panics at start. CORS tells browsers what a page may read; it does not protect the
API, so requests from other origins still reach the handler.

### Client IP behind a proxy

`RateLimit` counts by the address of the connection. Behind a load balancer every request has the
balancer's address, so say which networks are your proxies:

```go
httpx.RateLimit(l, httpx.RateLimitBy(httpx.ClientIP(netip.MustParsePrefix("10.0.0.0/8"))))
```

Only then is `X-Forwarded-For` read, from the right, up to the first address that is not a proxy. A
client can write anything into the rest of the header.

`ValidRequestID(id)` and `NewRequestID()` are the rules `RequestID` uses; other transports (gRPC,
message headers) use them to treat ids the same way.

## Other frameworks

Gin and Echo engines are `http.Handler`s, so the same middleware wraps them. Their modules pass the
same tests as plain `net/http` (the [`httpxtest`](testing-adapters.md) suite).

## Errors

`httpx.Handle(fn)` and `httpx.WriteError(w, r, err)` write:

```json
{"error":{"code":"not_found","message":"order 7 not found","request_id":"...","trace_id":"..."}}
```

`trace_id` is the trace of the request, also sent in the `X-Trace-ID` header. It is there when
tracing middleware stored it with `logger.WithTraceID`, as the [otel](otel.md) module's
`HTTPMiddleware` does, and left out otherwise. A client reports this one id, and it opens the trace
(in Jaeger: `http://localhost:16686/trace/<trace_id>`).

The status comes from `errs.KindOf(err)`. Internal errors get the message `internal error`, and their
full text is logged at error level with `slog.Default()`.

Errors with field details ([validate](validate.md)) also list them:

```json
{"error":{"code":"invalid","message":"items[1].sku is required","fields":[{"field":"items[1].sku","message":"is required"}]}}
```

`DecodeJSON` accepts one JSON value of at most 1 MiB. Every failure is `errs.Invalid` with a message
safe for clients: empty body, invalid JSON, wrong field type, more than one value, too large.
