# ratelimit/redis

A `ratelimit.Limiter` on Redis, with go-redis v9: all instances of a service share one limit.

Part of [go-corekit](https://github.com/AndreeJait/go-corekit). This folder is its own Go module.

```sh
go get github.com/AndreeJait/go-corekit/ratelimit/redis
```

- Guide: https://andreejait.github.io/go-corekit/packages/ratelimit-redis
- API: https://pkg.go.dev/github.com/AndreeJait/go-corekit/ratelimit/redis

Tests start real servers with testcontainers-go and need Docker; `go test -short ./...` skips them.
