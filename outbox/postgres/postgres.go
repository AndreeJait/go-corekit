// Package postgres is an [outbox.Store] in a PostgreSQL table, on pgx. It
// joins the transactions of a sql/postgres TxManager, so messages are saved
// with the business data:
//
//	txm := pgadapter.NewTxManager(pool) // github.com/AndreeJait/go-corekit/sql/postgres
//	store := postgres.New(txm)
//	pub := outbox.NewPublisher(store)            // business code publishes with this
//	a.Add("outbox-relay", outbox.NewRelay(store, broker))
//
// Create the table with [Schema] (or [SchemaFor]) in a migration. Several
// relays can run at once: each takes rows with FOR UPDATE SKIP LOCKED, so
// a message is published by one of them.
package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/AndreeJait/go-corekit/outbox"
	"github.com/AndreeJait/go-corekit/pubsub"
	pg "github.com/AndreeJait/go-corekit/sql/postgres"
	"github.com/AndreeJait/go-corekit/sqldb"
)

// DefaultTable is the table name used unless [WithTable] is given.
const DefaultTable = "outbox"

// Schema is the SQL that creates the default table.
var Schema = SchemaFor(DefaultTable)

// SchemaFor returns the SQL that creates an outbox table named table.
func SchemaFor(table string) string {
	return `CREATE TABLE IF NOT EXISTS ` + pgx.Identifier{table}.Sanitize() + ` (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    message_id text        NOT NULL,
    topic      text        NOT NULL,
    key        text        NOT NULL DEFAULT '',
    payload    bytea       NOT NULL,
    headers    jsonb       NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now()
);
`
}

// TxManager is what the store needs from sql/postgres's TxManager.
type TxManager interface {
	sqldb.TxManager
	DB(ctx context.Context) pg.DBTX
}

var _ outbox.Store = (*Store)(nil)

// Store is an [outbox.Store] in Postgres. It is safe for concurrent use.
type Store struct {
	txm   TxManager
	table string // plain name
	ident string // quoted identifier
}

// Option configures [New].
type Option func(*Store)

// WithTable stores messages in table instead of [DefaultTable].
func WithTable(table string) Option {
	return func(s *Store) {
		s.table = table
		s.ident = pgx.Identifier{table}.Sanitize()
	}
}

// New returns a Store that uses txm's pool and transactions.
func New(txm TxManager, opts ...Option) *Store {
	s := &Store{txm: txm}
	WithTable(DefaultTable)(s)
	for _, o := range opts {
		o(s)
	}
	return s
}

// CreateTable creates the table if it does not exist. Prefer [Schema] in a
// migration for production databases.
func (s *Store) CreateTable(ctx context.Context) error {
	if _, err := s.txm.DB(ctx).Exec(ctx, SchemaFor(s.table)); err != nil {
		return fmt.Errorf("outbox postgres: create table: %w", err)
	}
	return nil
}

// Pending returns how many messages wait to be relayed. The otel module's
// OutboxStore reports it as the corekit.outbox.pending gauge. It counts the
// whole table, so call it every few seconds at most, not per request.
func (s *Store) Pending(ctx context.Context) (int64, error) {
	var n int64
	if err := s.txm.DB(ctx).QueryRow(ctx, `SELECT count(*) FROM `+s.ident).Scan(&n); err != nil {
		return 0, fmt.Errorf("outbox postgres: pending: %w", err)
	}
	return n, nil
}

// Add implements [outbox.Store]. All messages go in with one statement.
func (s *Store) Add(ctx context.Context, msgs ...pubsub.Message) error {
	if len(msgs) == 0 {
		return nil
	}
	ids, topics, keys := make([]string, len(msgs)), make([]string, len(msgs)), make([]string, len(msgs))
	payloads, headers := make([][]byte, len(msgs)), make([]string, len(msgs))
	for i, m := range msgs {
		h, err := json.Marshal(m.Headers)
		if err != nil {
			return fmt.Errorf("outbox postgres: headers: %w", err)
		}
		if m.Headers == nil {
			h = []byte("{}")
		}
		payload := m.Payload
		if payload == nil {
			payload = []byte{}
		}
		ids[i], topics[i], keys[i], payloads[i], headers[i] = m.ID, m.Topic, m.Key, payload, string(h)
	}
	_, err := s.txm.DB(ctx).Exec(ctx, `INSERT INTO `+s.ident+` (message_id, topic, key, payload, headers)
		SELECT * FROM unnest($1::text[], $2::text[], $3::text[], $4::bytea[], $5::jsonb[])`,
		ids, topics, keys, payloads, headers)
	if err != nil {
		return fmt.Errorf("outbox postgres: add: %w", err)
	}
	return nil
}

// Relay implements [outbox.Store].
func (s *Store) Relay(ctx context.Context, limit int, publish func(ctx context.Context, msgs []pubsub.Message) error) (int, error) {
	var n int
	err := s.txm.WithinTx(ctx, func(ctx context.Context) error {
		db := s.txm.DB(ctx)
		rows, err := db.Query(ctx, `SELECT id, message_id, topic, key, payload, headers FROM `+s.ident+`
			ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED`, limit)
		if err != nil {
			return fmt.Errorf("outbox postgres: select: %w", err)
		}
		var ids []int64
		var msgs []pubsub.Message
		for rows.Next() {
			var id int64
			var m pubsub.Message
			if err := rows.Scan(&id, &m.ID, &m.Topic, &m.Key, &m.Payload, &m.Headers); err != nil {
				rows.Close()
				return fmt.Errorf("outbox postgres: scan: %w", err)
			}
			ids, msgs = append(ids, id), append(msgs, m)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("outbox postgres: select: %w", err)
		}
		if len(msgs) == 0 {
			return nil
		}
		if err := publish(ctx, msgs); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `DELETE FROM `+s.ident+` WHERE id = ANY($1)`, ids); err != nil {
			return fmt.Errorf("outbox postgres: delete: %w", err)
		}
		n = len(msgs)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}
