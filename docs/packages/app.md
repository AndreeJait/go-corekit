# app

Run the long-lived parts of a service (HTTP server, consumers, scheduler) together and stop them
cleanly.

```go
import "github.com/AndreeJait/go-corekit/app"
```

## Example

```go
a := app.New(app.WithStopTimeout(15 * time.Second), app.WithLogger(log))
a.Add("http", httpx.NewServer(cfg.HTTPAddr, handler))
a.Add("worker", app.ComponentFunc(func(ctx context.Context) error {
    return sub.Subscribe(ctx, "orders.created", handleOrderCreated)
}))
a.OnStop("postgres", func(context.Context) error { pool.Close(); return nil })

if err := a.Run(context.Background()); err != nil {
    log.Error("stopped with error", "err", err)
    os.Exit(1)
}
```

A component is anything with `Run(ctx context.Context) error` that blocks until `ctx` is canceled.

## When does it stop?

| Event | Result of `Run` |
|---|---|
| SIGINT or SIGTERM | `nil` after a clean stop |
| The `ctx` passed to `Run` is canceled | `nil` after a clean stop |
| A component returns an error or panics | that error, with the component name |
| A component returns `nil` early | `nil`; the others are stopped too |
| Components or hooks still running after the stop timeout | error matching `app.ErrStopTimeout`, listing their names |

After all components stop, the `OnStop` hooks run one by one in **reverse order** (register the
database first, so it closes last). A second signal during the stop kills the process as usual.

## Graceful shutdown inside a component

Use `app.ShutdownContext(ctx)` to get a context with the app's stop timeout, which is not canceled
together with `ctx`:

```go
<-ctx.Done()
sctx, cancel := app.ShutdownContext(ctx)
defer cancel()
return srv.Shutdown(sctx)
```

`httpx.Server` already does this.

## Options

| Option | Default |
|---|---|
| `WithStopTimeout(d)` | 15 s (`app.DefaultStopTimeout`) |
| `WithLogger(l)` | `slog.Default()` |
| `WithSignals(sigs...)` | SIGINT, SIGTERM. No arguments: no signal handling |
