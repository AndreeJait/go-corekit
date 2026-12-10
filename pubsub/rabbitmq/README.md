# pubsub/rabbitmq

The `pubsub` Publisher and Subscriber ports on RabbitMQ, with amqp091-go: publisher confirms, reconnects.

Part of [go-corekit](https://github.com/AndreeJait/go-corekit). This folder is its own Go module.

```sh
go get github.com/AndreeJait/go-corekit/pubsub/rabbitmq
```

- Guide: https://andreejait.github.io/go-corekit/packages/pubsub-rabbitmq
- API: https://pkg.go.dev/github.com/AndreeJait/go-corekit/pubsub/rabbitmq

Tests start real servers with testcontainers-go and need Docker; `go test -short ./...` skips them.
