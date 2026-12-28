# debug

Serve debugging endpoints on their own port: pprof profiles, runtime stats, build info and the
log level, which you can change without a restart.

```go
import "github.com/AndreeJait/go-corekit/debug"
```

## Example

```go
lv := new(slog.LevelVar)
log, _ := logger.New(logger.Options{Level: cfg.LogLevel, LevelVar: lv})
slog.SetDefault(log)

if cfg.DebugAddr != "" { // off unless an address is set
	a.Add("debug", debug.NewServer(cfg.DebugAddr, debug.WithLogLevel(lv)))
}
```

Keep it off the public port: it is a separate server, and the public handler should be your own
`http.ServeMux`.

## Addresses

| `DebugAddr` | Listens on |
|---|---|
| empty | nothing: don't add the server |
| `:6060` | `127.0.0.1:6060`, so only this machine can reach it |
| `0.0.0.0:6060` | every interface. Use it inside a container and publish the port to `127.0.0.1` on the host |

`debug.LocalAddr` does this mapping if you build your own server around `debug.Handler()`.

!!! warning "Don't serve http.DefaultServeMux in public"
    This package imports `net/http/pprof` and `expvar`. Both register their handlers on
    `http.DefaultServeMux` when imported. A public server that uses the default mux (a `nil`
    handler) would then serve pprof to everyone.

## Endpoints

| Path | What |
|---|---|
| `/debug/pprof/` | Profile index; `profile` (CPU), `heap`, `goroutine`, `allocs`, `block`, `mutex`, `trace` |
| `/debug/vars` | `expvar`: `memstats`, `cmdline` and your own vars |
| `GET /debug/runtime` | JSON: Go version, GOMAXPROCS, CPUs, goroutines, heap, GC count, pause and CPU share, uptime |
| `GET /debug/buildinfo` | JSON: module, version, VCS revision and time, Go version, dependencies |
| `GET /debug/loglevel` | `{"level":"INFO"}`, with `WithLogLevel` |
| `PUT /debug/loglevel` | Body `{"level":"debug"}` (`debug`, `info`, `warn`, `error`); 400 for anything else |

The write timeout is off, so CPU profiles and traces longer than a minute work.

```sh
go tool pprof http://127.0.0.1:6060/debug/pprof/profile?seconds=30   # CPU
go tool pprof http://127.0.0.1:6060/debug/pprof/heap                  # memory
curl -s 127.0.0.1:6060/debug/pprof/goroutine?debug=2 | less           # all stacks
curl -s -X PUT 127.0.0.1:6060/debug/loglevel -d '{"level":"debug"}'
```

## Options

| Option | Does |
|---|---|
| `WithLogLevel(lv)` | Serves `/debug/loglevel` for the `slog.LevelVar` given to `logger.Options` |
| `WithHandler(pattern, h)` | Adds your own endpoint, for example a cache dump |
