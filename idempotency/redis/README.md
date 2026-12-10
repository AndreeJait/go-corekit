# idempotency/redis

An `idempotency.Store` on Redis, with go-redis v9.

Part of [go-corekit](https://github.com/AndreeJait/go-corekit). This folder is its own Go module.

```sh
go get github.com/AndreeJait/go-corekit/idempotency/redis
```

- Guide: https://andreejait.github.io/go-corekit/packages/idempotency-stores#redis
- API: https://pkg.go.dev/github.com/AndreeJait/go-corekit/idempotency/redis

Tests start real servers with testcontainers-go and need Docker; `go test -short ./...` skips them.
