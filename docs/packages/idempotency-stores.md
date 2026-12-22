# idempotency stores

[`idempotency.Store`](idempotency.md) adapters for services with more than one instance. Both pass
the shared [idempotency suite](testing-adapters.md).

| Module | Use when |
|---|---|
| `idempotency/postgres` | results must survive restarts; you already run Postgres |
| `idempotency/redis` | fast, keys expire by themselves; losing keys on a Redis restart is acceptable |

## Postgres

```sh
go get github.com/AndreeJait/go-corekit/idempotency/postgres
```

```go
store := postgres.New(pool) // *pgxpool.Pool, *pgx.Conn or pgx.Tx
res, err := idempotency.Do(ctx, store, "pay:"+key, 24*time.Hour, charge)
```

Create the table in a migration. `postgres.Schema` holds the SQL for the default table
`idempotency_keys`; with `WithTable("name")`, use `postgres.SchemaFor("name")`:

```sql
-- +goose Up
CREATE TABLE IF NOT EXISTS idempotency_keys (
    key        text        PRIMARY KEY,
    done       boolean     NOT NULL DEFAULT false,
    result     bytea,
    expires_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS idempotency_keys_expires_at ON idempotency_keys (expires_at);

-- +goose Down
DROP TABLE idempotency_keys;
```

- `Claim` is one `INSERT ... ON CONFLICT` statement: atomic across instances.
- Expiry uses the **database clock**, so app servers' clocks don't matter.
- Expired rows are ignored but stay in the table: run `store.DeleteExpired(ctx)` from a
  scheduled job.

## Redis

```sh
go get github.com/AndreeJait/go-corekit/idempotency/redis
```

```go
store := redis.New(client) // any goredis.UniversalClient; keys are prefixed "idempotency:"
res, err := idempotency.Do(ctx, store, "pay:"+key, 24*time.Hour, charge)
```

- `Claim` and `Release` are Lua scripts: atomic.
- Keys expire through Redis TTLs (millisecond precision); nothing to clean up.
- `WithPrefix` changes the key prefix.

## When the store fails

Both stores return errors wrapped with the operation and key; `idempotency.Do` handles them the
same way for every store:

| Store call fails | What `Do` does | Effect |
|---|---|---|
| `Claim` (store down) | returns the error; `fn` does **not** run | safe: the caller retries later |
| `Complete` after `fn` succeeded | returns the error | `fn` **has run**, but its result was not saved. The key stays claimed until `ttl`, so calls in that window get `ErrInProgress` |
| `Release` after `fn` failed | returns both errors joined | the key stays claimed until `ttl` |

So keep `ttl` no longer than the window in which a retry may arrive. Redis: keys lost in a
restart without persistence let an operation run again.
