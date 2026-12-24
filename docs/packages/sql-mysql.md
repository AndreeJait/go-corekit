# sql/mysql

MySQL through `database/sql` and [go-sql-driver/mysql](https://github.com/go-sql-driver/mysql).
Transactions use [`sqldb.Manager`](sqldb.md) from the root module.

```sh
go get github.com/AndreeJait/go-corekit/sql/mysql
```

## Config

| Field | Env (with `envPrefix:"MYSQL_"`) | Default |
|---|---|---|
| `DSN` | `MYSQL_DSN`, e.g. `user:pass@tcp(localhost:3306)/app` | required |
| `MaxOpenConns` | `MYSQL_MAX_OPEN_CONNS` | `10` |
| `MaxIdleConns` | `MYSQL_MAX_IDLE_CONNS` | `10` |
| `ConnMaxLifetime` | `MYSQL_CONN_MAX_LIFETIME` (keep below the server's `wait_timeout`) | `1h` |
| `ConnMaxIdleTime` | `MYSQL_CONN_MAX_IDLE_TIME` | `30m` |
| `ConnectTimeout` | `MYSQL_CONNECT_TIMEOUT` | `5s` |

`Open` always sets `parseTime=true`, so `DATETIME` and `TIMESTAMP` scan into `time.Time`.

## Example

```go
db, err := mysql.Open(ctx, cfg.MySQL) // pings: fails fast if the DB is down
if err != nil {
    return err
}
a.OnStop("mysql", func(context.Context) error { return db.Close() })

txm := sqldb.NewManager(db)           // sqldb.TxManager for services
checks.Add("mysql", mysql.Check(db))  // readiness check
```

## Using it with sqlc

Generate with `engine: mysql` and the default `database/sql` package. Pass `txm.DB(ctx)` to `New`:

```go
func (r *OrderRepo) Create(ctx context.Context, o order.Order) error {
    return sqlcgen.New(r.txm.DB(ctx)).CreateOrder(ctx, sqlcgen.CreateOrderParams{ID: o.ID, Total: o.Total})
}
```

## Behaviour

Transactions behave as in [`sqldb`](sqldb.md#behaviour). Tables must use InnoDB (the default) to
roll back. `Open` fails with `mysql: parse dsn` or `mysql: ping`; nothing is left open.

## Tracing

`Open` takes options. `WithOpenDB` builds the pool with your function instead of `sql.OpenDB`, for
example with [otelsql](https://github.com/XSAM/otelsql) for a span per query:

```go
tp := otelkit.ChildSpansOnly(otel.GetTracerProvider()) // spans only inside a request, message or job
db, err := mysql.Open(ctx, cfg.MySQL, mysql.WithOpenDB(func(c driver.Connector) *sql.DB {
    return otelsql.OpenDB(c, otelsql.WithTracerProvider(tp),
        otelsql.WithSpanOptions(otelsql.SpanOptions{OmitConnResetSession: true}))
}))
```

The pool settings from `Config` still apply. See [otel](otel.md#databases-and-redis).
