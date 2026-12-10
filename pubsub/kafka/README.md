# pubsub/kafka

The `pubsub` Publisher and Subscriber ports on Apache Kafka, with franz-go.

Part of [go-corekit](https://github.com/AndreeJait/go-corekit). This folder is its own Go module.

```sh
go get github.com/AndreeJait/go-corekit/pubsub/kafka
```

- Guide: https://andreejait.github.io/go-corekit/packages/pubsub-kafka
- API: https://pkg.go.dev/github.com/AndreeJait/go-corekit/pubsub/kafka

Tests start real servers with testcontainers-go and need Docker; `go test -short ./...` skips them.
