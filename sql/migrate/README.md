# sql/migrate

SQL migrations for Postgres and MySQL on goose's Provider API: embedded files, locking, a small CLI.

Part of [go-corekit](https://github.com/AndreeJait/go-corekit). This folder is its own Go module.

```sh
go get github.com/AndreeJait/go-corekit/sql/migrate
```

- Guide: https://andreejait.github.io/go-corekit/packages/sql-migrate
- API: https://pkg.go.dev/github.com/AndreeJait/go-corekit/sql/migrate

Tests start real servers with testcontainers-go and need Docker; `go test -short ./...` skips them.
