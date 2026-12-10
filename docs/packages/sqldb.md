# sqldb

The transaction **port**, and its implementation for `database/sql`.

```go
import "github.com/AndreeJait/go-corekit/sqldb"
```

## Port

```go
type TxManager interface {
    WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
}
```

The transaction travels in the context, so business code never sees `*sql.Tx`.

## Example

```go
txm := sqldb.NewManager(db) // db is *sql.DB

// Repository: ask the manager for the current connection.
func (r *OrderRepo) Create(ctx context.Context, o Order) error {
    return sqlcgen.New(r.txm.DB(ctx)).CreateOrder(ctx, ...)
}

// Service: one transaction around several calls.
err := txm.WithinTx(ctx, func(ctx context.Context) error {
    if err := orders.Create(ctx, o); err != nil {
        return err
    }
    return outbox.Add(ctx, event) // same transaction
})
```

## Behaviour

| Case | Result |
|---|---|
| `fn` returns `nil` | commit |
| `fn` returns an error | rollback, the error is returned |
| `fn` panics | rollback, then the panic continues |
| `WithinTx` inside `WithinTx` | joins the outer transaction; only the outermost commits |
| `DB(ctx)` outside a transaction | the pool (`*sql.DB`) |

`sqldb.DBTX` matches what sqlc generates for `database/sql`. `sqldb.WithTxOptions` sets the isolation
level. Each `Manager` only sees its own transactions.

Implementations: `sqldb.Manager` for `database/sql` (here; MySQL, or Postgres through pgx's stdlib
driver) · [`sql/postgres`](sql-postgres.md) for pgx pools · [`mongo`](mongo.md) on sessions (own modules).
