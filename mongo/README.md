# mongo

MongoDB with the official v2 driver: client setup, a transaction manager on sessions, typed collections.

Part of [go-corekit](https://github.com/AndreeJait/go-corekit). This folder is its own Go module.

```sh
go get github.com/AndreeJait/go-corekit/mongo
```

- Guide: https://andreejait.github.io/go-corekit/packages/mongo
- API: https://pkg.go.dev/github.com/AndreeJait/go-corekit/mongo

Tests start real servers with testcontainers-go and need Docker; `go test -short ./...` skips them.
