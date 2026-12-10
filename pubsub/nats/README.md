# pubsub/nats

The `pubsub` Publisher and Subscriber ports on NATS JetStream, with nats.go.

Part of [go-corekit](https://github.com/AndreeJait/go-corekit). This folder is its own Go module.

```sh
go get github.com/AndreeJait/go-corekit/pubsub/nats
```

- Guide: https://andreejait.github.io/go-corekit/packages/pubsub-nats
- API: https://pkg.go.dev/github.com/AndreeJait/go-corekit/pubsub/nats

Tests start real servers with testcontainers-go and need Docker; `go test -short ./...` skips them.
