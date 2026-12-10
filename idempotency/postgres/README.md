# idempotency/postgres

An `idempotency.Store` in a PostgreSQL table, on pgx v5.

Part of [go-corekit](https://github.com/AndreeJait/go-corekit). This folder is its own Go module.

```sh
go get github.com/AndreeJait/go-corekit/idempotency/postgres
```

- Guide: https://andreejait.github.io/go-corekit/packages/idempotency-stores#postgres
- API: https://pkg.go.dev/github.com/AndreeJait/go-corekit/idempotency/postgres

Tests start real servers with testcontainers-go and need Docker; `go test -short ./...` skips them.
