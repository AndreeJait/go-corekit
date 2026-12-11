# sql/postgres

PostgreSQL on a [pgx](https://github.com/jackc/pgx) v5 pool, and the [`sqldb`](sqldb.md) transaction
manager for it.

```sh
go get github.com/AndreeJait/go-corekit/sql/postgres
```

## Config

| Field | Env (with `envPrefix:"POSTGRES_"`) | Default |
|---|---|---|
| `URL` | `POSTGRES_URL` | required |
| `MaxConns` | `POSTGRES_MAX_CONNS` | `10` |
| `MinConns` | `POSTGRES_MIN_CONNS` | `0` |
| `MaxConnLifetime` | `POSTGRES_MAX_CONN_LIFETIME` | `1h` |
| `MaxConnIdleTime` | `POSTGRES_MAX_CONN_IDLE_TIME` | `30m` |
| `ConnectTimeout` | `POSTGRES_CONNECT_TIMEOUT` | `5s` |

## Example

```go
type Config struct {
    Postgres postgres.Config `envPrefix:"POSTGRES_"`
}

pool, err := postgres.Open(ctx, cfg.Postgres) // pings: fails fast if the DB is down
if err != nil {
    return err
}
a.OnStop("postgres", func(context.Context) error { pool.Close(); return nil })

txm := postgres.NewTxManager(pool)              // sqldb.TxManager for services
checks.Add("postgres", postgres.Check(pool))    // readiness check
```

`postgres.WithTracer(t)` sets a pgx query tracer on every connection, for example
[otelpgx](https://github.com/exaring/otelpgx) for a span per query (see [otel](otel.md)):

```go
pool, err := postgres.Open(ctx, cfg.Postgres, postgres.WithTracer(otelpgx.NewTracer()))
```

## Using it with sqlc

Generate with `sql_package: "pgx/v5"`. The generated `DBTX` interface is a subset of
`postgres.DBTX`, so pass `txm.DB(ctx)` to `New`:

```yaml
# sqlc.yaml
version: "2"
sql:
  - engine: postgresql
    schema: migrations
    queries: queries
    gen:
      go:
        package: sqlcgen
        out: internal/adapter/postgres/sqlcgen
        sql_package: pgx/v5
```

```go
type OrderRepo struct{ txm *postgres.TxManager }

func (r *OrderRepo) Create(ctx context.Context, o order.Order) error {
    // In WithinTx this is the transaction, otherwise the pool.
    return sqlcgen.New(r.txm.DB(ctx)).CreateOrder(ctx, sqlcgen.CreateOrderParams{ID: o.ID, Total: o.Total})
}
```

`goose` reads the same `migrations` folder as sqlc's `schema`: see [sql/migrate](sql-migrate.md).

## Behaviour

Same as [`sqldb`](sqldb.md#behaviour): commit on `nil`, rollback on error or panic, nested calls
join the outer transaction. Also:

- Rollback runs even when `ctx` is already cancelled, so the connection returns to the pool clean.
- `WithTxOptions(pgx.TxOptions{...})` sets the isolation level or read-only mode.
- `Open` fails with `postgres: parse url` or `postgres: ping`; nothing is left open.
