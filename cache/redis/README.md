# cache/redis

The `cache` port on Redis, with go-redis v9.

Part of [go-corekit](https://github.com/AndreeJait/go-corekit). This folder is its own Go module.

```sh
go get github.com/AndreeJait/go-corekit/cache/redis
```

- Guide: https://andreejait.github.io/go-corekit/packages/cache-redis
- API: https://pkg.go.dev/github.com/AndreeJait/go-corekit/cache/redis

Tests start real servers with testcontainers-go and need Docker; `go test -short ./...` skips them.
