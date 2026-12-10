// Package postgres is an [idempotency.Store] in a PostgreSQL table, on pgx.
// Use it when several instances of a service must agree on which requests
// or messages already ran.
//
//	store := postgres.New(pool) // pool is a *pgxpool.Pool
//	res, err := idempotency.Do(ctx, store, "pay:"+key, 24*time.Hour, charge)
//
// Create the table with [Schema] (or [SchemaFor]) in a migration (or [Store.CreateTable] in
// tests), and run [Store.DeleteExpired] from a scheduled job to keep it
// small. Expiry uses the database clock, so app servers' clocks don't matter.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/AndreeJait/go-corekit/idempotency"
)

// DefaultTable is the table name used unless [WithTable] is given.
const DefaultTable = "idempotency_keys"

// Schema is the SQL that creates the default table. Copy it into a
// migration; with [WithTable], use [SchemaFor].
var Schema = SchemaFor(DefaultTable)

// SchemaFor returns the SQL that creates the table and its expiry index.
func SchemaFor(table string) string {
	return `CREATE TABLE IF NOT EXISTS ` + pgx.Identifier{table}.Sanitize() + ` (
    key        text        PRIMARY KEY,
    done       boolean     NOT NULL DEFAULT false,
    result     bytea,
    expires_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS ` + pgx.Identifier{table + "_expires_at"}.Sanitize() + ` ON ` + pgx.Identifier{table}.Sanitize() + ` (expires_at);
`
}

// DB is the part of pgx the store uses. *pgxpool.Pool, *pgx.Conn and
// pgx.Tx implement it.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

var _ idempotency.Store = (*Store)(nil)

// Store is an [idempotency.Store] in Postgres. It is safe for concurrent use.
type Store struct {
	db    DB
	table string // quoted identifier
	name  string // plain name, for the index
}

// Option configures [New].
type Option func(*Store)

// WithTable stores keys in table instead of [DefaultTable].
func WithTable(table string) Option {
	return func(s *Store) {
		s.name = table
		s.table = pgx.Identifier{table}.Sanitize()
	}
}

// New returns a Store that keeps keys in db.
func New(db DB, opts ...Option) *Store {
	s := &Store{db: db}
	WithTable(DefaultTable)(s)
	for _, o := range opts {
		o(s)
	}
	return s
}

// CreateTable creates the store's table and index if they don't exist.
// Prefer [Schema] in a migration for production databases.
func (s *Store) CreateTable(ctx context.Context) error {
	if _, err := s.db.Exec(ctx, SchemaFor(s.name)); err != nil {
		return fmt.Errorf("idempotency postgres: create table: %w", err)
	}
	return nil
}

// Claim implements [idempotency.Store]. One statement inserts the key, or
// takes it over if it expired; the primary key makes it atomic.
func (s *Store) Claim(ctx context.Context, key string, ttl time.Duration) (idempotency.Record, bool, error) {
	claimSQL := `INSERT INTO ` + s.table + ` AS k (key, done, result, expires_at)
		VALUES ($1, false, NULL, now() + $2::bigint * interval '1 microsecond')
		ON CONFLICT (key) DO UPDATE SET done = false, result = NULL, expires_at = EXCLUDED.expires_at
		WHERE k.expires_at <= now()
		RETURNING true`
	readSQL := `SELECT done, result FROM ` + s.table + ` WHERE key = $1 AND expires_at > now()`

	// The key can be released or expire between the two statements; then
	// try to claim again. Three rounds are plenty.
	for range 3 {
		var claimed bool
		err := s.db.QueryRow(ctx, claimSQL, key, ttl.Microseconds()).Scan(&claimed)
		if err == nil {
			return idempotency.Record{}, true, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return idempotency.Record{}, false, fmt.Errorf("idempotency postgres: claim: %w", err)
		}
		var rec idempotency.Record
		err = s.db.QueryRow(ctx, readSQL, key).Scan(&rec.Done, &rec.Result)
		if err == nil {
			return rec, false, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return idempotency.Record{}, false, fmt.Errorf("idempotency postgres: read: %w", err)
		}
	}
	return idempotency.Record{}, false, errors.New("idempotency postgres: claim: key keeps changing, try again")
}

// Complete implements [idempotency.Store].
func (s *Store) Complete(ctx context.Context, key string, result []byte, ttl time.Duration) error {
	if result == nil {
		result = []byte{} // store empty, not NULL: a done key always has a result
	}
	_, err := s.db.Exec(ctx, `INSERT INTO `+s.table+` (key, done, result, expires_at)
		VALUES ($1, true, $2, now() + $3::bigint * interval '1 microsecond')
		ON CONFLICT (key) DO UPDATE SET done = true, result = EXCLUDED.result, expires_at = EXCLUDED.expires_at`,
		key, result, ttl.Microseconds())
	if err != nil {
		return fmt.Errorf("idempotency postgres: complete: %w", err)
	}
	return nil
}

// Release implements [idempotency.Store]. It does nothing for a completed key.
func (s *Store) Release(ctx context.Context, key string) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM `+s.table+` WHERE key = $1 AND NOT done`, key); err != nil {
		return fmt.Errorf("idempotency postgres: release: %w", err)
	}
	return nil
}

// DeleteExpired removes expired keys and returns how many it removed. Run
// it from a scheduled job; expired keys are already ignored by Claim.
func (s *Store) DeleteExpired(ctx context.Context) (int64, error) {
	tag, err := s.db.Exec(ctx, `DELETE FROM `+s.table+` WHERE expires_at <= now()`)
	if err != nil {
		return 0, fmt.Errorf("idempotency postgres: delete expired: %w", err)
	}
	return tag.RowsAffected(), nil
}
