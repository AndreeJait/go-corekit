# sql/migrate

SQL migrations for Postgres and MySQL, embedded in your binary. Built on
[goose](https://github.com/pressly/goose)'s `Provider` API, so there is no global state.

```sh
go get github.com/AndreeJait/go-corekit/sql/migrate
```

## Migration files

One file per version, in goose's format:

```sql
-- migrations/00001_orders.sql
-- +goose Up
CREATE TABLE orders (id BIGINT PRIMARY KEY, total BIGINT NOT NULL);

-- +goose Down
DROP TABLE orders;
```

sqlc can read the same folder as its `schema`: it ignores the `Down` sections.

## Example: migrate on start

```go
//go:embed migrations/*.sql
var migrations embed.FS

db := stdlib.OpenDBFromPool(pool) // from a pgx pool; or the *sql.DB from sql/mysql
m, err := migrate.New(db, migrate.Postgres, migrations,
    migrate.WithDir("migrations"), migrate.WithLogger(log))
if err != nil {
    return err
}
if err := m.Up(ctx); err != nil {
    return err
}
```

## Example: a migrate command

```go
// cmd/migrate/main.go
if err := m.Run(ctx, os.Args[1:], os.Stdout); err != nil {
    log.Fatal(err)
}
```

| Command | Does |
|---|---|
| `up` | apply all pending migrations |
| `down` | roll back the latest migration |
| `down-to <ver>` | roll back until `<ver>` is the latest (`0` = all) |
| `status` | list migrations and whether they are applied |
| `version` | print the latest applied version |

## Behaviour

- **Several instances at once**: migrations are locked (Postgres advisory lock, MySQL lock table).
  One instance applies them; the others wait, then find nothing pending.
- **A failing file** stops the run. Earlier files stay applied; the error names the file.
  Postgres runs each file in a transaction. MySQL cannot roll back DDL, so a half-applied file
  must be fixed by hand.
- `New` checks the files (duplicate versions, bad names) without touching the database.
- Options: `WithDir`, `WithTable` (default `goose_db_version`), `WithLogger`.
