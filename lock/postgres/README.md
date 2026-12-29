# lock/postgres

A `lock.Locker` on Postgres advisory locks, with pgx v5: one instance does the work, without Redis.

Part of [go-corekit](https://github.com/AndreeJait/go-corekit). This folder is its own Go module.

```sh
go get github.com/AndreeJait/go-corekit/lock/postgres
```

- Guide: https://andreejait.github.io/go-corekit/packages/lock-postgres
- API: https://pkg.go.dev/github.com/AndreeJait/go-corekit/lock/postgres

Tests start real servers with testcontainers-go and need Docker; `go test -short ./...` skips them.
