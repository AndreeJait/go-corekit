// Package sqldb is the transaction port: run several repository calls in one
// database transaction without passing *sql.Tx through business code.
//
// The service depends on [TxManager]; repositories ask for the current
// connection with the adapter's DB(ctx) method, which returns the
// transaction if one is open in ctx, or the pool otherwise:
//
//	err := txm.WithinTx(ctx, func(ctx context.Context) error {
//		if err := orders.Create(ctx, o); err != nil { // uses the tx from ctx
//			return err
//		}
//		return outbox.Add(ctx, event) // same tx
//	})
//
// [Manager] implements the port for database/sql (MySQL, or Postgres through
// pgx's stdlib driver). The sql/postgres module implements it for pgx pools.
package sqldb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// TxManager runs functions inside a transaction.
type TxManager interface {
	// WithinTx runs fn in a transaction carried by the context passed to fn.
	// If fn returns an error or panics, the transaction is rolled back;
	// otherwise it is committed.
	//
	// When ctx already carries a transaction, fn joins it: there is no new
	// transaction and no commit; the outermost WithinTx decides.
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// DBTX is what sqlc-generated code needs (the database/sql flavour). Both
// *sql.DB and *sql.Tx implement it.
type DBTX interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

var _ TxManager = (*Manager)(nil)

// Manager is a [TxManager] for database/sql.
type Manager struct {
	db   *sql.DB
	opts *sql.TxOptions
}

// Option configures [NewManager].
type Option func(*Manager)

// WithTxOptions sets the options (isolation level, read-only) for new
// transactions.
func WithTxOptions(o *sql.TxOptions) Option { return func(m *Manager) { m.opts = o } }

// NewManager returns a Manager for db.
func NewManager(db *sql.DB, opts ...Option) *Manager {
	m := &Manager{db: db}
	for _, o := range opts {
		o(m)
	}
	return m
}

type txKey struct{ m *Manager }

// WithinTx implements [TxManager].
func (m *Manager) WithinTx(ctx context.Context, fn func(ctx context.Context) error) (err error) {
	if _, ok := ctx.Value(txKey{m}).(*sql.Tx); ok {
		return fn(ctx)
	}
	tx, err := m.db.BeginTx(ctx, m.opts)
	if err != nil {
		return fmt.Errorf("sqldb: begin: %w", err)
	}
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
			panic(r)
		}
	}()
	if err := fn(context.WithValue(ctx, txKey{m}, tx)); err != nil {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			return errors.Join(err, fmt.Errorf("sqldb: rollback: %w", rbErr))
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sqldb: commit: %w", err)
	}
	return nil
}

// DB returns the transaction in ctx if there is one, otherwise the pool.
// Pass the result to sqlc's New(db).
func (m *Manager) DB(ctx context.Context) DBTX {
	if tx, ok := ctx.Value(txKey{m}).(*sql.Tx); ok {
		return tx
	}
	return m.db
}

// InTx reports whether ctx carries a transaction of this manager.
func (m *Manager) InTx(ctx context.Context) bool {
	_, ok := ctx.Value(txKey{m}).(*sql.Tx)
	return ok
}
