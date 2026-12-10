# pubsub/kafka

The [`pubsub`](pubsub.md) ports on Apache Kafka, with [franz-go](https://github.com/twmb/franz-go).

```sh
go get github.com/AndreeJait/go-corekit/pubsub/kafka
```

## Config

| Field | Env (with `envPrefix:"KAFKA_"`) | Default |
|---|---|---|
| `Brokers` | `KAFKA_BROKERS` (comma separated) | required |
| `ClientID` | `KAFKA_CLIENT_ID` | — |
| `Group` | `KAFKA_GROUP` (consumer group; required to subscribe) | — |
| `AutoCreateTopics` | `KAFKA_AUTO_CREATE_TOPICS` | `false` |

## Example

```go
pub, err := kafka.NewPublisher(cfg.Kafka) // extra kgo.Opt for SASL, TLS, compression
if err != nil {
    return err
}
a.OnStop("kafka-producer", func(context.Context) error { pub.Close(); return nil })
checks.Add("kafka", pub.Check())

sub := kafka.NewSubscriber(cfg.Kafka, kafka.WithRedeliveryDelay(time.Second))
a.Add("orders-consumer", app.ComponentFunc(func(ctx context.Context) error {
    return sub.Subscribe(ctx, "orders.created", h)
}))
```

## Behaviour

- `Message.Key` is the record key: same key, same partition, **order kept**. `Message.ID` is the
  `message-id` header; `Headers` are record headers.
- Each partition is handled by its own goroutine, in order. An offset is committed only after the
  handler returned `nil` (marked, then committed every few seconds, on rebalance and on shutdown).
- A failed record is **retried in place** after the redelivery delay (default 1 s): Kafka has no
  per-message nack. It holds up its partition, so use `middleware.DeadLetter`.
- A new group starts at the **oldest** record.
- `Subscribe` returns an error if `Group` is empty or no broker answers. On shutdown it commits,
  leaves the group and returns `nil`.
- Topics are not created unless `AutoCreateTopics` is on (then with the broker's defaults).
