// Package postgres connects to PostgreSQL with a pgx pool and implements the
// [sqldb.TxManager] port for it.
//
//	pool, err := postgres.Open(ctx, cfg.Postgres)
//	if err != nil {
//		return err
//	}
//	defer pool.Close()
//
//	txm := postgres.NewTxManager(pool)
//	repo := NewOrderRepo(txm)           // repo calls sqlcgen.New(txm.DB(ctx))
//	svc := NewOrderService(repo, txm)   // service depends on sqldb.TxManager
//	checks.Add("postgres", postgres.Check(pool))
//
// [DBTX] matches the interface that sqlc generates with sql_package
// "pgx/v5", so [TxManager.DB] can be passed straight to sqlc's New.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/AndreeJait/go-corekit/health"
	"github.com/AndreeJait/go-corekit/sqldb"
)

// Config is the pool configuration. It has env tags for the config package:
//
//	type Config struct {
//		Postgres postgres.Config `envPrefix:"POSTGRES_"` // POSTGRES_URL, POSTGRES_MAX_CONNS, ...
//	}
type Config struct {
	// URL is a connection string, as URL or key=value pairs, e.g.
	// postgres://user:pass@localhost:5432/app?sslmode=disable.
	URL string `env:"URL" required:"true"`
	// MaxConns is the largest number of open connections.
	MaxConns int32 `env:"MAX_CONNS" default:"10"`
	// MinConns is the number of connections kept open when idle.
	MinConns int32 `env:"MIN_CONNS" default:"0"`
	// MaxConnLifetime closes connections older than this.
	MaxConnLifetime time.Duration `env:"MAX_CONN_LIFETIME" default:"1h"`
	// MaxConnIdleTime closes connections idle for longer than this.
	MaxConnIdleTime time.Duration `env:"MAX_CONN_IDLE_TIME" default:"30m"`
	// ConnectTimeout limits each new connection and the first ping in Open.
	ConnectTimeout time.Duration `env:"CONNECT_TIMEOUT" default:"5s"`
}

// OpenOption configures [Open].
type OpenOption func(*pgxpool.Config)

// WithTracer sets the pgx query tracer of every connection, for example
// otelpgx.NewTracer() for OpenTelemetry spans on each query.
func WithTracer(t pgx.QueryTracer) OpenOption {
	return func(c *pgxpool.Config) { c.ConnConfig.Tracer = t }
}

// Open creates a pool from cfg and pings the server, so a wrong URL or a
// database that is down fails here and not on the first request.
// Zero values in cfg keep pgx's defaults. Close the pool on shutdown.
func Open(ctx context.Context, cfg Config, opts ...OpenOption) (*pgxpool.Pool, error) {
	pc, err := pgxpool.ParseConfig(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("postgres: parse url: %w", err)
	}
	for _, o := range opts {
		o(pc)
	}
	if cfg.MaxConns > 0 {
		pc.MaxConns = cfg.MaxConns
	}
	if cfg.MinConns > 0 {
		pc.MinConns = cfg.MinConns
	}
	if cfg.MaxConnLifetime > 0 {
		pc.MaxConnLifetime = cfg.MaxConnLifetime
	}
	if cfg.MaxConnIdleTime > 0 {
		pc.MaxConnIdleTime = cfg.MaxConnIdleTime
	}
	if cfg.ConnectTimeout > 0 {
		pc.ConnConfig.ConnectTimeout = cfg.ConnectTimeout
	}
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, fmt.Errorf("postgres: new pool: %w", err)
	}
	pingCtx := ctx
	if cfg.ConnectTimeout > 0 {
		var cancel context.CancelFunc
		pingCtx, cancel = context.WithTimeout(ctx, cfg.ConnectTimeout)
		defer cancel()
	}
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres: ping: %w", err)
	}
	return pool, nil
}

// Check returns a health check that pings the pool.
func Check(pool *pgxpool.Pool) health.CheckFunc {
	return pool.Ping
}

// DBTX is what sqlc-generated code needs (the pgx/v5 flavour), including
// :copyfrom and :batch queries. Both *pgxpool.Pool and pgx.Tx implement it.
type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	CopyFrom(ctx context.Context, table pgx.Identifier, columns []string, src pgx.CopyFromSource) (int64, error)
	SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults
}

var (
	_ sqldb.TxManager = (*TxManager)(nil)
	_ DBTX            = (*pgxpool.Pool)(nil)
	_ DBTX            = pgx.Tx(nil)
)

// TxManager is a [sqldb.TxManager] for a pgx pool.
type TxManager struct {
	pool *pgxpool.Pool
	opts pgx.TxOptions
}

// Option configures [NewTxManager].
type Option func(*TxManager)

// WithTxOptions sets the options (isolation level, access mode) for new
// transactions.
func WithTxOptions(o pgx.TxOptions) Option { return func(m *TxManager) { m.opts = o } }

// NewTxManager returns a TxManager for pool.
func NewTxManager(pool *pgxpool.Pool, opts ...Option) *TxManager {
	m := &TxManager{pool: pool}
	for _, o := range opts {
		o(m)
	}
	return m
}

type txKey struct{ m *TxManager }

// WithinTx implements [sqldb.TxManager]: fn runs in a transaction that
// is committed if fn returns nil and rolled back if fn returns an error or
// panics. Inside a transaction of this manager, fn joins it.
func (m *TxManager) WithinTx(ctx context.Context, fn func(ctx context.Context) error) (err error) {
	if m.InTx(ctx) {
		return fn(ctx)
	}
	tx, err := m.pool.BeginTx(ctx, m.opts)
	if err != nil {
		return fmt.Errorf("postgres: begin: %w", err)
	}
	// Roll back even if ctx is cancelled, so the connection goes back clean.
	rollback := func() error { return tx.Rollback(context.WithoutCancel(ctx)) }
	defer func() {
		if r := recover(); r != nil {
			_ = rollback()
			panic(r)
		}
	}()
	if err := fn(context.WithValue(ctx, txKey{m}, tx)); err != nil {
		if rbErr := rollback(); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			return errors.Join(err, fmt.Errorf("postgres: rollback: %w", rbErr))
		}
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: commit: %w", err)
	}
	return nil
}

// DB returns the transaction in ctx if there is one, otherwise the pool.
// Pass the result to sqlc's New.
func (m *TxManager) DB(ctx context.Context) DBTX {
	if tx, ok := ctx.Value(txKey{m}).(pgx.Tx); ok {
		return tx
	}
	return m.pool
}

// InTx reports whether ctx carries a transaction of this manager.
func (m *TxManager) InTx(ctx context.Context) bool {
	_, ok := ctx.Value(txKey{m}).(pgx.Tx)
	return ok
}
