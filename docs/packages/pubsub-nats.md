# pubsub/nats

The [`pubsub`](pubsub.md) ports on NATS **JetStream**, with [nats.go](https://github.com/nats-io/nats.go).

```sh
go get github.com/AndreeJait/go-corekit/pubsub/nats
```

## Config

| Field | Env (with `envPrefix:"NATS_"`) | Default |
|---|---|---|
| `URL` | `NATS_URL` | `nats://127.0.0.1:4222` |
| `Name` | `NATS_NAME` (connection name) | — |
| `Group` | `NATS_GROUP` (required to subscribe) | — |
| `Stream` | `NATS_STREAM` (one existing stream for all topics) | — (one stream per topic) |
| `MaxAckPending` | `NATS_MAX_ACK_PENDING` | `100` |

## Example

```go
nc, err := nats.Connect(cfg.NATS) // reconnects forever
if err != nil {
    return err
}
a.OnStop("nats", func(context.Context) error { return nc.Drain() })
checks.Add("nats", nats.Check(nc))

pub, _ := nats.NewPublisher(nc, cfg.NATS)
sub, _ := nats.NewSubscriber(nc, cfg.NATS)
a.Add("orders-consumer", app.ComponentFunc(func(ctx context.Context) error {
    return sub.Subscribe(ctx, "orders.created", h)
}))
```

## Behaviour

- The topic is the **subject**. Without `Stream`, each topic gets a stream on first use, named after
  it (`orders.created` → `orders_created`) with the server's defaults. With `Stream`, that stream
  must exist and cover all topics (e.g. subjects `orders.>`).
- **Duplicates dropped**: `Nats-Msg-Id` is `<topic>:<id>`, so publishing the same message twice to
  the same topic within the stream's duplicate window stores it once.
- Each group has a durable pull consumer per topic (`<group>_<topic>`). Ack after `nil`; on error,
  nack with the redelivery delay (default 1 s).
- `Message.ID` and `Key` travel as `Message-Id` and `Message-Key` headers.
