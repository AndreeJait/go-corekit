# pubsub/rabbitmq

The [`pubsub`](pubsub.md) ports on RabbitMQ, with [amqp091-go](https://github.com/rabbitmq/amqp091-go).

```sh
go get github.com/AndreeJait/go-corekit/pubsub/rabbitmq
```

## Config

| Field | Env (with `envPrefix:"RABBITMQ_"`) | Default |
|---|---|---|
| `URL` | `RABBITMQ_URL`, e.g. `amqp://guest:guest@localhost:5672/` | required |
| `Exchange` | `RABBITMQ_EXCHANGE` | `pubsub` |
| `Group` | `RABBITMQ_GROUP` (required to subscribe) | — |
| `DeclareGroups` | `RABBITMQ_DECLARE_GROUPS` (comma separated) | — |
| `Prefetch` | `RABBITMQ_PREFETCH` (unacked messages = handler goroutines) | `10` |

## Topology

```
publish(topic) ──> exchange "pubsub" (topic, durable) ──routing key = topic──> queue "<group>.<topic>"
```

Every group gets every message; the members of a group share its queue.

!!! warning "Messages before the first subscriber"
    RabbitMQ drops a message no queue is bound to. A group's queue exists once that group has
    subscribed. To keep messages published before that (a new service, a fresh environment), list
    the groups in `DeclareGroups` on the **publisher**.

## Example

```go
pub, err := rabbitmq.NewPublisher(ctx, cfg.Rabbit)
if err != nil {
    return err
}
a.OnStop("rabbitmq", func(context.Context) error { return pub.Close() })
checks.Add("rabbitmq", pub.Check())

sub := rabbitmq.NewSubscriber(cfg.Rabbit)
a.Add("orders-consumer", app.ComponentFunc(func(ctx context.Context) error {
    return sub.Subscribe(ctx, "orders.created", h)
}))
```

## Behaviour

- Messages are **persistent**; `Publish` waits for **publisher confirms**.
- Ack after the handler returned `nil`; on error, nack + requeue after the redelivery delay (default 1 s).
- **Reconnects**: the subscriber reconnects after a lost connection (`WithReconnectDelay`); the
  publisher reconnects on the next `Publish`. Tested by restarting the broker.
- `Message.ID` is the AMQP `message-id`; `Key` is the `message-key` header.
- On shutdown the handlers finish the message they hold; unacked messages go back to the queue.
