# health

Liveness and readiness endpoints.

```go
import "github.com/AndreeJait/go-corekit/health"
```

## Example

```go
h := health.New(health.WithTimeout(2 * time.Second))
h.Add("postgres", pool.Ping)
h.Add("redis", func(ctx context.Context) error { return rdb.Ping(ctx).Err() })

mux.Handle("GET /livez", h.LiveHandler())
mux.Handle("GET /readyz", h.ReadyHandler())
```

## Behaviour

- **Liveness** always answers `200 {"status":"up"}` and never calls dependencies. A failing database
  must not make the orchestrator restart a healthy process.
- **Readiness** runs all checks **in parallel**. All up: `200`. Any down: `503` with each check's
  status, error and duration:

```json
{"status":"down","checks":{"postgres":{"status":"up","duration_ns":812000},
 "redis":{"status":"down","error":"health: check timed out","duration_ns":2000000000}}}
```

- Each check has its own timeout (default 2 s). A check that ignores its context is still reported
  `down` after the timeout, so the endpoint never hangs.
- A panicking check is reported `down`.
