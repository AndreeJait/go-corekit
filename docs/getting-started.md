# Getting started

## Requirements

Go 1.25 or newer. We support the two latest Go releases, the same as the Go team.

## Install the root module

```sh
go get github.com/AndreeJait/go-corekit
```

The root module only uses the standard library. It holds the ports (interfaces) and light helpers.

## Add an adapter

Each adapter is a separate module. Install only the ones you use:

```sh
go get github.com/AndreeJait/go-corekit/pubsub/kafka   # example, see the package map for status
```

## Use it inside a hexagonal service

go-corekit is built to be used with
[go-hex-starter](https://github.com/AndreeJait/go-hex-starter): your core depends on the
ports, and `main.go` picks the adapters.

## A first service

The root module alone is enough to run a small service:

```go
package main

import (
    "context"
    "log/slog"
    "net/http"
    "os"
    "time"

    "github.com/AndreeJait/go-corekit/app"
    "github.com/AndreeJait/go-corekit/config"
    "github.com/AndreeJait/go-corekit/errs"
    "github.com/AndreeJait/go-corekit/health"
    "github.com/AndreeJait/go-corekit/httpx"
    "github.com/AndreeJait/go-corekit/logger"
)

type Config struct {
    HTTPAddr string `env:"HTTP_ADDR" default:":8080"`
    LogLevel string `env:"LOG_LEVEL" default:"info"`
}

func main() {
    var cfg Config
    if err := config.Load(&cfg); err != nil {
        slog.Error("config", "err", err)
        os.Exit(1)
    }
    log, err := logger.New(logger.Options{Level: cfg.LogLevel})
    if err != nil {
        slog.Error("logger", "err", err)
        os.Exit(1)
    }
    slog.SetDefault(log)

    h := health.New()
    mux := http.NewServeMux()
    mux.Handle("GET /livez", h.LiveHandler())
    mux.Handle("GET /readyz", h.ReadyHandler())
    mux.Handle("GET /orders/{id}", httpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
        return errs.Newf(errs.NotFound, "order %s not found", r.PathValue("id"))
    }))

    a := app.New(app.WithLogger(log))
    a.Add("http", httpx.NewServer(cfg.HTTPAddr, httpx.Chain(mux,
        httpx.RequestID(), httpx.AccessLog(log), httpx.Recover(log), httpx.Timeout(10*time.Second))))
    if err := a.Run(context.Background()); err != nil {
        log.Error("stopped", "err", err)
        os.Exit(1)
    }
}
```

`curl localhost:8080/orders/7` answers `404 {"error":{"code":"not_found","message":"order 7 not found",...}}`,
and `Ctrl+C` stops it gracefully.

The [package map](packages/index.md) lists every package and adapter, with its status.
