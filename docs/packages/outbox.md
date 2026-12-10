# outbox

Publish messages **reliably** from a service that writes to a database. Messages are saved in the
same transaction as the business data; a relay publishes them to the broker afterwards.

```go
import "github.com/AndreeJait/go-corekit/outbox"
```

## Why

Writing to the database and then publishing to the broker are two steps. If the process dies
between them, the order exists but `orders.created` is never sent (or the other way round). With
the outbox, the message is a row in the same transaction: both are saved or neither is.

## Example

```go
store := outboxpg.New(txm)        // outbox/postgres (or outbox/mysql), same txm as the repositories
pub := outbox.NewPublisher(store) // a pubsub.Publisher: business code does not know about the outbox

err := txm.WithinTx(ctx, func(ctx context.Context) error {
    if err := orders.Create(ctx, o); err != nil {
        return err
    }
    return pub.Publish(ctx, pubsub.Message{Topic: "orders.created", Key: o.ID, Payload: body})
})

// main.go: move saved messages to the broker
a.Add("outbox-relay", outbox.NewRelay(store, kafkaPublisher,
    outbox.WithInterval(time.Second), outbox.WithBatchSize(100)))
```

## Behaviour

| Case | Result |
|---|---|
| Transaction commits | messages are saved; the relay publishes them |
| Transaction rolls back | nothing is saved, nothing is published |
| Process dies after commit | the messages wait in the table; the relay publishes them when it runs again |
| Broker down | the relay logs the error and retries after the interval; messages stay saved |
| Several relays | each batch is locked (`FOR UPDATE SKIP LOCKED`): a message is published by one relay |
| Broker accepted a batch, relay died before deleting it | the batch is published again: **at least once** |

Order: oldest first within a batch. With several relays, batches can overtake each other.
`Publisher.Publish` fills empty IDs and rejects a message without topic before saving anything.

## Store port

```go
type Store interface {
    Add(ctx context.Context, msgs ...pubsub.Message) error // joins the tx in ctx
    Relay(ctx context.Context, limit int, publish func(ctx context.Context, msgs []pubsub.Message) error) (int, error)
}
```

Stores: [`outbox/postgres` and `outbox/mysql`](outbox-stores.md) (own modules). Shared suite:
`outbox/outboxtest`.
