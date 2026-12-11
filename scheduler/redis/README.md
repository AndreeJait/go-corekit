# scheduler/redis

A `scheduler.Locker` on Redis, with go-redis v9: a job runs once per tick across instances.

Part of [go-corekit](https://github.com/AndreeJait/go-corekit). This folder is its own Go module.

```sh
go get github.com/AndreeJait/go-corekit/scheduler/redis
```

- Guide: https://andreejait.github.io/go-corekit/packages/scheduler-redis
- API: https://pkg.go.dev/github.com/AndreeJait/go-corekit/scheduler/redis

Tests start real servers with testcontainers-go and need Docker; `go test -short ./...` skips them.
