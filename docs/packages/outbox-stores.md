# outbox stores

[`outbox.Store`](outbox.md) adapters. Both pass the shared `outboxtest` suite, including a real
"crash after commit" test.

| Module | Joins transactions of | Needs |
|---|---|---|
| `outbox/postgres` | [`sql/postgres`](sql-postgres.md) `TxManager` | PostgreSQL |
| `outbox/mysql` | `sqldb.Manager` on [`sql/mysql`](sql-mysql.md) | MySQL 8.0+ (`SKIP LOCKED`) |

## Postgres

```sh
go get github.com/AndreeJait/go-corekit/outbox/postgres
```

```go
txm := pgadapter.NewTxManager(pool)
store := outboxpg.New(txm) // table "outbox"; WithTable to change
```

Migration (`outboxpg.Schema`, or `SchemaFor(name)`):

```sql
-- +goose Up
CREATE TABLE IF NOT EXISTS outbox (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    message_id text        NOT NULL,
    topic      text        NOT NULL,
    key        text        NOT NULL DEFAULT '',
    payload    bytea       NOT NULL,
    headers    jsonb       NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE outbox;
```

## MySQL

```sh
go get github.com/AndreeJait/go-corekit/outbox/mysql
```

```go
txm := sqldb.NewManager(db)
store := outboxmysql.New(txm)
```

Migration (`outboxmysql.Schema`, or `SchemaFor(name)`):

```sql
-- +goose Up
CREATE TABLE IF NOT EXISTS `outbox` (
    id         BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY,
    message_id VARCHAR(255) NOT NULL,
    topic      VARCHAR(255) NOT NULL,
    `key`      VARCHAR(255) NOT NULL DEFAULT '',
    payload    LONGBLOB     NOT NULL,
    headers    JSON         NOT NULL,
    created_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6)
) ENGINE=InnoDB;

-- +goose Down
DROP TABLE `outbox`;
```

## Behaviour (both)

- `Add` writes all messages with one statement, in the transaction from `ctx`.
- `Relay` locks the oldest rows with `FOR UPDATE SKIP LOCKED`, publishes them, and **deletes** them
  in the same transaction. If publishing fails, the transaction rolls back and the rows stay.

## Pending messages

Both stores have `Pending(ctx) (int64, error)`, the number of messages waiting to be relayed. The
[otel](otel.md#outbox-relay) module's `OutboxStore` reports it as the `corekit.outbox.pending` gauge.
The relay calls it after rounds that moved messages and every 5 s otherwise, never during a metrics
export. It counts the whole table.
