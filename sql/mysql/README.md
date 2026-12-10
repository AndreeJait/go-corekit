# sql/mysql

MySQL through `database/sql` and go-sql-driver/mysql, with health checks; transactions via `sqldb.Manager`.

Part of [go-corekit](https://github.com/AndreeJait/go-corekit). This folder is its own Go module.

```sh
go get github.com/AndreeJait/go-corekit/sql/mysql
```

- Guide: https://andreejait.github.io/go-corekit/packages/sql-mysql
- API: https://pkg.go.dev/github.com/AndreeJait/go-corekit/sql/mysql

Tests start real servers with testcontainers-go and need Docker; `go test -short ./...` skips them.
