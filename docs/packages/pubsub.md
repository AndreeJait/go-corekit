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

- A **panic** in the handler counts as an error: the message is delivered again.

## Middleware

`pubsub/middleware` wraps handlers. It behaves the same on every adapter (the shared suite checks
dead-lettering on each broker).

```go
import "github.com/AndreeJait/go-corekit/pubsub/middleware"

h := pubsub.Chain(svc.OnOrderCreated,
    middleware.Log(log),                        // logs the final outcome
    middleware.DeadLetter(pub),                 // after retries: publish to "<topic>.dlq", then ack
    middleware.Retry(retry.Policy{MaxAttempts: 5}),
    middleware.Idempotent(store, 24*time.Hour), // skip messages already handled
    middleware.Recover(),                       // a panic becomes an error, so it is retried
)
```

| Middleware | Does |
|---|---|
| `Recover()` | turns a panic into an error wrapping `middleware.ErrPanic` |
| `Log(l)` | logs failures at Error, successes at Debug, with topic, id, duration |
| `Retry(policy)` | retries in process with backoff ([retry](retry.md)); `retry.Permanent` errors are not retried |
| `DeadLetter(pub, opts...)` | publishes a failed message to `<topic>.dlq` (`WithDLQTopic` to rename) with headers `dlq-topic` and `dlq-error`, then acks it. If that publish fails, the message is redelivered. Not used during shutdown |
| `Idempotent(store, ttl, opts...)` | runs the handler once per `<topic>:<id>` (`WithKey` to change) with [idempotency](idempotency.md); a duplicate that arrives while the first is running is redelivered later |

Without `DeadLetter`, a message that always fails is redelivered forever, and on Kafka it blocks its
partition.

## In-memory broker

Each topic is a queue: messages published before anyone subscribes wait for a subscriber. A failed
message goes back to the queue after the redelivery delay (`memory.WithRedeliveryDelay`, default
50 ms). A panicking handler counts as an error. Messages are lost on restart.

Adapters: `pubsub/memory` (here) · [`pubsub/kafka`](pubsub-kafka.md),
[`pubsub/rabbitmq`](pubsub-rabbitmq.md), [`pubsub/nats`](pubsub-nats.md),
[`pubsub/redisstream`](pubsub-redisstream.md) (own modules). To publish from inside a database
transaction, see [outbox](outbox.md).
