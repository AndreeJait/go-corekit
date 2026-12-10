# pubsub/redisstream

The [`pubsub`](pubsub.md) ports on **Redis Streams**, with [go-redis](https://github.com/redis/go-redis) v9.

```sh
go get github.com/AndreeJait/go-corekit/pubsub/redisstream
```

## Example

```go
pub := redisstream.NewPublisher(client, redisstream.WithMaxLen(100_000)) // any goredis.UniversalClient
sub := redisstream.NewSubscriber(client, "billing",                    // the consumer group
    redisstream.WithRedeliveryDelay(30*time.Second))

a.Add("orders-consumer", app.ComponentFunc(func(ctx context.Context) error {
    return sub.Subscribe(ctx, "orders.created", h)
}))
```

## Behaviour

- The topic is the **stream key**; each group is a Redis **consumer group**. A new group starts at
  the beginning of the stream, so messages published before its first subscribe are kept.
- `XACK` after the handler returned `nil`. A failed message stays **pending** and is claimed again
  (`XAUTOCLAIM`) once idle for the redelivery delay (default 5 s). Messages held by a member that
  died are claimed the same way.
- Keep the redelivery delay **longer than your slowest handler**, or another member claims a
  message that is still being handled.
- Streams grow until trimmed: `WithMaxLen(n)` trims to about `n` entries on each publish. Trimmed
  entries are gone even if a group has not read them.
- Stops within about a second after shutdown (reads block for 1 s at a time).
