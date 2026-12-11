# otel

OpenTelemetry traces and metrics setup, plus tracing for HTTP servers and clients, pubsub and logs.

Part of [go-corekit](https://github.com/AndreeJait/go-corekit). This folder is its own Go module.

```sh
go get github.com/AndreeJait/go-corekit/otel
```

- Guide: https://andreejait.github.io/go-corekit/packages/otel
- API: https://pkg.go.dev/github.com/AndreeJait/go-corekit/otel

Unit tests run in-process. `e2e/` is a separate, unreleased module with integration tests (one trace
across HTTP, Postgres, Kafka and Connect); it needs Docker, and `go test -short ./...` skips it.
