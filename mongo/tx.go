package mongo

import (
	"context"
	"errors"
	"fmt"

	driver "go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/AndreeJait/go-corekit/sqldb"
)

var _ sqldb.TxManager = (*TxManager)(nil)

// TxManager is a [sqldb.TxManager] on MongoDB sessions. Transactions need a
// replica set or a sharded cluster; a single standalone server rejects them.
//
// Operations join the transaction when they get the ctx passed to fn: the
// driver reads the session from it. There is no DB(ctx) method as in the SQL
// adapters.
type TxManager struct {
	client *driver.Client
	opts   *options.TransactionOptionsBuilder
}

// TxOption configures [NewTxManager].
type TxOption func(*TxManager)

// WithTxOptions sets the transaction options (read concern, write concern,
// read preference).
func WithTxOptions(o *options.TransactionOptionsBuilder) TxOption {
	return func(m *TxManager) { m.opts = o }
}

// NewTxManager returns a TxManager for client.
func NewTxManager(client *driver.Client, opts ...TxOption) *TxManager {
	m := &TxManager{client: client}
	for _, o := range opts {
		o(m)
	}
	return m
}

type txKey struct{ m *TxManager }

// Error labels set by the server or driver (the driver keeps its own
// constants internal).
const (
	labelTransient     = "TransientTransactionError"
	labelUnknownCommit = "UnknownTransactionCommitResult"
)

// WithinTx implements [sqldb.TxManager]: fn runs in a transaction that is
// committed if fn returns nil and aborted if fn returns an error or panics.
// Inside a transaction of this manager, fn joins it.
//
// Unlike the driver's Session.WithTransaction, fn runs once: WithinTx never
// re-runs it on a TransientTransactionError. Retry the whole call yourself
// if you want that (see [IsTransient]). A commit with an unknown result is
// retried, as the driver does.
func (m *TxManager) WithinTx(ctx context.Context, fn func(ctx context.Context) error) (err error) {
	if m.InTx(ctx) {
		return fn(ctx)
	}
	sess, err := m.client.StartSession()
	if err != nil {
		return fmt.Errorf("mongo: start session: %w", err)
	}
	defer sess.EndSession(context.WithoutCancel(ctx))

	if m.opts != nil {
		err = sess.StartTransaction(m.opts)
	} else {
		err = sess.StartTransaction()
	}
	if err != nil {
		return fmt.Errorf("mongo: start transaction: %w", err)
	}
	abort := func() error { return sess.AbortTransaction(context.WithoutCancel(ctx)) }
	defer func() {
		if r := recover(); r != nil {
			_ = abort()
			panic(r)
		}
	}()

	tctx := driver.NewSessionContext(context.WithValue(ctx, txKey{m}, true), sess)
	if err := fn(tctx); err != nil {
		if abErr := abort(); abErr != nil {
			return errors.Join(err, fmt.Errorf("mongo: abort: %w", abErr))
		}
		return err
	}
	for attempt := 1; ; attempt++ {
		err = sess.CommitTransaction(ctx)
		if err == nil {
			return nil
		}
		if attempt == 3 || !hasLabel(err, labelUnknownCommit) {
			return fmt.Errorf("mongo: commit: %w", err)
		}
	}
}

// InTx reports whether ctx carries a transaction of this manager.
func (m *TxManager) InTx(ctx context.Context) bool {
	v, _ := ctx.Value(txKey{m}).(bool)
	return v
}

// IsTransient reports whether err is a TransientTransactionError: the whole
// transaction can be retried from the start (for example after a write
// conflict or a primary step-down).
func IsTransient(err error) bool {
	return hasLabel(err, labelTransient)
}

func hasLabel(err error, label string) bool {
	var le driver.LabeledError
	return errors.As(err, &le) && le.HasErrorLabel(label)
}
