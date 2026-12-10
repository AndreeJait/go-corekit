# pubsub

The publish/subscribe **port**, plus an in-memory broker.

```go
import (
    "github.com/AndreeJait/go-corekit/pubsub"        // port
    "github.com/AndreeJait/go-corekit/pubsub/memory" // in-memory adapter
)
```

## Port

```go
type Message struct {
    ID      string            // filled with a random id when empty
    Topic   string            // required
    Key     string            // groups related messages (e.g. order id)
    Payload []byte
    Headers map[string]string // e.g. trace context
}

type Publisher interface {
    Publish(ctx context.Context, msgs ...Message) error
}

type Handler func(ctx context.Context, msg Message) error // nil = ack, error = redeliver

type Subscriber interface {
    Subscribe(ctx context.Context, topic string, h Handler) error // blocks; nil after ctx is canceled
}
```

## Example

```go
broker := memory.New() // Kafka, RabbitMQ, NATS or Redis Streams in production

_ = broker.Publish(ctx, pubsub.Message{Topic: "orders.created", Key: o.ID, Payload: body})

a.Add("orders-consumer", app.ComponentFunc(func(ctx context.Context) error {
    return broker.Subscribe(ctx, "orders.created", func(ctx context.Context, m pubsub.Message) error {
        return svc.OnOrderCreated(ctx, m.Payload)
    })
}))
```

## Delivery rules (all adapters)

- **At least once.** A message is acknowledged only when the handler returns `nil`. On error, or if
  the process dies, it is delivered again. Handlers must be **idempotent**; see
  [idempotency](idempotency.md).
- **No global order.** Some adapters keep order per `Key`; do not rely on it unless the adapter says so.
- **Shared work.** Several subscribers on one topic split the messages (like one Kafka consumer
  group). The group name is adapter config.
- `Subscribe` may call the handler from several goroutines.

`pubsub.Middleware` and `pubsub.Chain` wrap handlers (logging, retry, dead letter: planned).

## In-memory broker

Each topic is a queue: messages published before anyone subscribes wait for a subscriber. A failed
message goes back to the queue after the redelivery delay (`memory.WithRedeliveryDelay`, default
50 ms). A panicking handler counts as an error. Messages are lost on restart.

Adapters: `pubsub/memory` (here) · `pubsub/kafka`, `pubsub/rabbitmq`, `pubsub/nats`,
`pubsub/redisstream` (planned, own modules).
