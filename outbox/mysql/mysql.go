// Package mysql is an [outbox.Store] in a MySQL table. It joins the
// transactions of a sqldb.Manager (database/sql), so messages are saved
// with the business data:
//
//	txm := sqldb.NewManager(db) // db from github.com/AndreeJait/go-corekit/sql/mysql
//	store := mysql.New(txm)
//	pub := outbox.NewPublisher(store)            // business code publishes with this
//	a.Add("outbox-relay", outbox.NewRelay(store, broker))
//
// Create the table with [Schema] (or [SchemaFor]) in a migration. It needs
// MySQL 8.0 or newer: several relays can run at once because each takes
// rows with FOR UPDATE SKIP LOCKED.
package mysql

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/AndreeJait/go-corekit/outbox"
	"github.com/AndreeJait/go-corekit/pubsub"
	"github.com/AndreeJait/go-corekit/sqldb"
)

// DefaultTable is the table name used unless [WithTable] is given.
const DefaultTable = "outbox"

// Schema is the SQL that creates the default table.
var Schema = SchemaFor(DefaultTable)

// SchemaFor returns the SQL that creates an outbox table named table.
func SchemaFor(table string) string {
	return `CREATE TABLE IF NOT EXISTS ` + quote(table) + ` (
    id         BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY,
    message_id VARCHAR(255) NOT NULL,
    topic      VARCHAR(255) NOT NULL,
    ` + "`key`" + `      VARCHAR(255) NOT NULL DEFAULT '',
    payload    LONGBLOB     NOT NULL,
    headers    JSON         NOT NULL,
    created_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6)
) ENGINE=InnoDB
`
}

func quote(name string) string { return "`" + strings.ReplaceAll(name, "`", "``") + "`" }

// TxManager is what the store needs: *sqldb.Manager implements it.
type TxManager interface {
	sqldb.TxManager
	DB(ctx context.Context) sqldb.DBTX
}

var _ outbox.Store = (*Store)(nil)

// Store is an [outbox.Store] in MySQL. It is safe for concurrent use.
type Store struct {
	txm   TxManager
	table string // plain name
	ident string // quoted identifier
}

// Option configures [New].
type Option func(*Store)

// WithTable stores messages in table instead of [DefaultTable].
func WithTable(table string) Option {
	return func(s *Store) { s.table, s.ident = table, quote(table) }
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
	if _, err := s.txm.DB(ctx).ExecContext(ctx, SchemaFor(s.table)); err != nil {
		return fmt.Errorf("outbox mysql: create table: %w", err)
	}
	return nil
}

// Pending returns how many messages wait to be relayed. The otel module's
// OutboxStore reports it as the corekit.outbox.pending gauge. It counts the
// whole table, so call it every few seconds at most, not per request.
func (s *Store) Pending(ctx context.Context) (int64, error) {
	var n int64
	if err := s.txm.DB(ctx).QueryRowContext(ctx, `SELECT COUNT(*) FROM `+s.ident).Scan(&n); err != nil {
		return 0, fmt.Errorf("outbox mysql: pending: %w", err)
	}
	return n, nil
}

// Add implements [outbox.Store]. All messages go in with one statement.
func (s *Store) Add(ctx context.Context, msgs ...pubsub.Message) error {
	if len(msgs) == 0 {
		return nil
	}
	var q strings.Builder
	q.WriteString("INSERT INTO " + s.ident + " (message_id, topic, `key`, payload, headers) VALUES ")
	args := make([]any, 0, 5*len(msgs))
	for i, m := range msgs {
		h := []byte("{}")
		if m.Headers != nil {
			var err error
			if h, err = json.Marshal(m.Headers); err != nil {
				return fmt.Errorf("outbox mysql: headers: %w", err)
			}
		}
		payload := m.Payload
		if payload == nil {
			payload = []byte{}
		}
		if i > 0 {
			q.WriteString(", ")
		}
		q.WriteString("(?, ?, ?, ?, ?)")
		args = append(args, m.ID, m.Topic, m.Key, payload, string(h))
	}
	if _, err := s.txm.DB(ctx).ExecContext(ctx, q.String(), args...); err != nil {
		return fmt.Errorf("outbox mysql: add: %w", err)
	}
	return nil
}

// Relay implements [outbox.Store].
func (s *Store) Relay(ctx context.Context, limit int, publish func(ctx context.Context, msgs []pubsub.Message) error) (int, error) {
	var n int
	err := s.txm.WithinTx(ctx, func(ctx context.Context) error {
		db := s.txm.DB(ctx)
		rows, err := db.QueryContext(ctx, "SELECT id, message_id, topic, `key`, payload, headers FROM "+s.ident+
			" ORDER BY id LIMIT ? FOR UPDATE SKIP LOCKED", limit)
		if err != nil {
			return fmt.Errorf("outbox mysql: select: %w", err)
		}
		defer rows.Close()
		var ids []any
		var msgs []pubsub.Message
		for rows.Next() {
			var id int64
			var m pubsub.Message
			var h []byte
			if err := rows.Scan(&id, &m.ID, &m.Topic, &m.Key, &m.Payload, &h); err != nil {
				return fmt.Errorf("outbox mysql: scan: %w", err)
			}
			if err := json.Unmarshal(h, &m.Headers); err != nil {
				return fmt.Errorf("outbox mysql: headers of row %d: %w", id, err)
			}
			ids, msgs = append(ids, id), append(msgs, m)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("outbox mysql: select: %w", err)
		}
		_ = rows.Close()
		if len(msgs) == 0 {
			return nil
		}
		if err := publish(ctx, msgs); err != nil {
			return err
		}
		in := strings.TrimSuffix(strings.Repeat("?, ", len(ids)), ", ")
		if _, err := db.ExecContext(ctx, "DELETE FROM "+s.ident+" WHERE id IN ("+in+")", ids...); err != nil {
			return fmt.Errorf("outbox mysql: delete: %w", err)
		}
		n = len(msgs)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}
