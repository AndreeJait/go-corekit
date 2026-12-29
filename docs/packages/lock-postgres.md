# lock/postgres

A [`lock.Locker`](lock.md) on Postgres advisory locks, with [pgx](https://github.com/jackc/pgx) v5: no
table, no migration, no Redis.

```sh
go get github.com/AndreeJait/go-corekit/lock/postgres
```

## Example

```go
locker := postgres.New(pool, postgres.WithPrefix("orders:")) // *pgxpool.Pool
a.OnStop("locks", locker.Close)

s := memory.NewScheduler(memory.WithLocker(locker))
```

## Behaviour

Passes the shared [lock and scheduler suites](testing-adapters.md), also with two instances taking
turns.

- An advisory lock belongs to a connection. The locker takes one connection out of the pool at the
  first `Lock` and uses it for all its locks. It is extra to the pool's `MaxConns`, and closing the
  pool does not wait for it.
- The locker releases a lock itself when its ttl is over.
- If the process dies, Postgres frees its locks at once, before the ttl.
- If the connection breaks, the locks held at that moment are lost, and another instance can take
  them. The next `Lock` connects again.
- Locks belong to the database: services that share one need different prefixes.
- Does not work through PgBouncer in **transaction** mode. Connect directly or in session mode.
