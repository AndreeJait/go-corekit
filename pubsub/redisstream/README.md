# pubsub/redisstream

The `pubsub` Publisher and Subscriber ports on Redis Streams, with go-redis v9.

Part of [go-corekit](https://github.com/AndreeJait/go-corekit). This folder is its own Go module.

```sh
go get github.com/AndreeJait/go-corekit/pubsub/redisstream
```

- Guide: https://andreejait.github.io/go-corekit/packages/pubsub-redisstream
- API: https://pkg.go.dev/github.com/AndreeJait/go-corekit/pubsub/redisstream

Tests start real servers with testcontainers-go and need Docker; `go test -short ./...` skips them.
