# outbox/mysql

An `outbox.Store` in a MySQL 8 table: save messages in the business transaction, relay them later.

Part of [go-corekit](https://github.com/AndreeJait/go-corekit). This folder is its own Go module.

```sh
go get github.com/AndreeJait/go-corekit/outbox/mysql
```

- Guide: https://andreejait.github.io/go-corekit/packages/outbox-stores#mysql
- API: https://pkg.go.dev/github.com/AndreeJait/go-corekit/outbox/mysql

Tests start real servers with testcontainers-go and need Docker; `go test -short ./...` skips them.
