# sql/postgres

PostgreSQL on a pgx v5 pool, with a transaction manager for the `sqldb` port.

Part of [go-corekit](https://github.com/AndreeJait/go-corekit). This folder is its own Go module.

```sh
go get github.com/AndreeJait/go-corekit/sql/postgres
```

- Guide: https://andreejait.github.io/go-corekit/packages/sql-postgres
- API: https://pkg.go.dev/github.com/AndreeJait/go-corekit/sql/postgres

Tests start real servers with testcontainers-go and need Docker; `go test -short ./...` skips them.
