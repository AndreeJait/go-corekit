# logger

Set up `log/slog` and add fields from the context (request id, trace id, your own) to every record.

```go
import "github.com/AndreeJait/go-corekit/logger"
```

## Example

```go
log, err := logger.New(logger.Options{Format: "json", Level: "info"})
if err != nil { ... }
slog.SetDefault(log)

ctx = logger.WithRequestID(ctx, "req-42")
ctx = logger.WithAttrs(ctx, slog.String("tenant", "t1"))
log.InfoContext(ctx, "order created", "order_id", 7)
// {"time":"...","level":"INFO","msg":"order created","order_id":7,"request_id":"req-42","tenant":"t1"}
```

Use the `...Context` methods (`InfoContext`, `ErrorContext`); plain `Info` has no context to read.
`httpx.RequestID()` puts the request id in the context for you.

## Options

| Field | Values | Default |
|---|---|---|
| `Format` | `json`, `text` | `json` |
| `Level` | `debug`, `info`, `warn`, `error` | `info` |
| `Writer` | any `io.Writer` | `os.Stdout` |
| `AddSource` | add file:line | `false` |

To add context fields to your own handler, wrap it with `logger.NewContextHandler(h)`.
