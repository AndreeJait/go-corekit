# mongo

MongoDB with the official [v2 driver](https://github.com/mongodb/mongo-go-driver): client setup, the
[`sqldb.TxManager`](sqldb.md) port on sessions, and a small typed collection helper.

```sh
go get github.com/AndreeJait/go-corekit/mongo
```

## Config

| Field | Env (with `envPrefix:"MONGO_"`) | Default |
|---|---|---|
| `URI` | `MONGO_URI`, e.g. `mongodb://localhost:27017/?replicaSet=rs0` | required |
| `Database` | `MONGO_DATABASE` (not used by `Open`; for your code) | — |
| `MaxPoolSize` | `MONGO_MAX_POOL_SIZE` | `100` |
| `ConnectTimeout` | `MONGO_CONNECT_TIMEOUT` (connect + server selection) | `5s` |

## Example

```go
client, err := mongo.Open(ctx, cfg.Mongo) // pings the primary
if err != nil {
    return err
}
a.OnStop("mongo", client.Disconnect)

orders := mongo.NewCollection[Order](client.Database(cfg.Mongo.Database).Collection("orders"))
txm := mongo.NewTxManager(client)
checks.Add("mongo", mongo.Check(client))

err = txm.WithinTx(ctx, func(ctx context.Context) error {
    _, err := orders.Insert(ctx, o) // ctx carries the session: this write is in the transaction
    return err
})
```

## Typed collection

| Method | Returns |
|---|---|
| `FindOne(ctx, filter, opts...)` | `T`, or an `errs.NotFound` error |
| `Find(ctx, filter, opts...)` | `[]T` (empty, never nil) |
| `Insert(ctx, doc)` | the `_id`; duplicate key → `errs.Conflict` |
| `Replace(ctx, filter, doc)` | `errs.NotFound` if nothing matched |
| `Delete(ctx, filter)` | `errs.NotFound` if nothing matched |
| `Count(ctx, filter)` | number of matches |
| `Coll()` | the driver collection, for everything else |

Errors keep the driver error too: `errors.Is(err, driver.ErrNoDocuments)` (the driver's `mongo` package) still works.

## Behaviour

- Transactions need a **replica set** or sharded cluster. A single-node replica set is fine for
  development (`mongod --replSet rs0`).
- Commit on `nil`, abort on error or panic, nested calls join the outer transaction.
- `fn` runs **once**. The driver's `WithTransaction` re-runs it on a `TransientTransactionError`;
  this manager does not. Check `mongo.IsTransient(err)` and retry the whole call with
  [`retry`](retry.md) if you want that. A commit with an unknown result is retried (up to 3 times).
- `Open` fails with `mongo: connect` (bad URI) or `mongo: ping`; nothing is left open.

## Tracing

```go
client, err := mongo.Open(ctx, cfg.Mongo, mongo.WithTracing())
```

`WithTracing` gives each command a client span named after the command and collection (`find
orders`), with `db.system.name`, `db.namespace`, `db.operation.name` and `db.collection.name`. The
spans go through the global tracer provider. A span starts only under a recording span (a request,
message or job), and the command text is not recorded, since it can hold personal data. A failed
command marks its span failed, with the server's error name (`CommandNotFound`) as `error.type`.
OpenTelemetry's contrib otelmongo only supports the v1 driver, so this monitor is built in.
`WithMonitor` sets any other `event.CommandMonitor`. See [otel](otel.md#databases-and-redis).
