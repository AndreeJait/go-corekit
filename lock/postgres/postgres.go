// Package postgres is a [lock.Locker] on Postgres advisory locks with pgx
// v5, for services that have Postgres but no Redis.
//
//	locker := postgres.New(pool) // *pgxpool.Pool
//	s := memory.NewScheduler(memory.WithLocker(locker))
//
// Postgres ties an advisory lock to a connection, not to a time. The Locker
// therefore takes one connection out of the pool at the first Lock, uses it
// for all its locks, and releases each lock itself when its ttl is over. If
// the process dies, Postgres frees its locks at once instead of after the
// ttl; if the connection breaks, the locks held at that moment are lost, and
// another instance can take them.
//
// That connection does not count against the pool's MaxConns, and closing
// the pool does not wait for it. Call [Locker.Close] at shutdown, or let the
// end of the process close it.
//
// Connect directly or through a pooler in session mode: advisory locks do
// not work with PgBouncer in transaction mode.
package postgres

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/AndreeJait/go-corekit/lock"
)

var _ lock.Locker = (*Locker)(nil)

// queryTimeout limits each lock and unlock query. They do not wait for
// anything, so a slow one means the server or the network has a problem.
const queryTimeout = 5 * time.Second

// Locker is a [lock.Locker] on Postgres. It is safe for concurrent use.
// Create it with [New].
type Locker struct {
	pool   *pgxpool.Pool
	prefix string

	// mu guards the fields below and the use of conn, which can run one
	// query at a time.
	mu   sync.Mutex
	conn *pgx.Conn
	held map[string]*held // by prefixed key
}

type held struct {
	l     *Locker
	key   string
	timer *time.Timer
}

// Option configures [New].
type Option func(*Locker)

// WithPrefix puts prefix in front of every key. Advisory locks belong to
// the database, so services that share one and use the same keys need
// different prefixes.
func WithPrefix(prefix string) Option { return func(l *Locker) { l.prefix = prefix } }

// New returns a Locker that connects with the settings of pool. Close the
// pool yourself.
func New(pool *pgxpool.Pool, opts ...Option) *Locker {
	l := &Locker{pool: pool, held: map[string]*held{}}
	for _, o := range opts {
		o(l)
	}
	return l
}

// Lock implements [lock.Locker]. It returns [lock.ErrLocked] if the key is
// held, and a wrapped error if Postgres cannot be reached.
func (l *Locker) Lock(ctx context.Context, key string, ttl time.Duration) (lock.Lock, error) {
	key = l.prefix + key
	l.mu.Lock()
	defer l.mu.Unlock()
	// Postgres would give the same connection the same lock twice.
	if _, ok := l.held[key]; ok {
		return nil, lock.ErrLocked
	}
	var ok bool
	if err := l.query(ctx, "SELECT pg_try_advisory_lock(hashtextextended($1, 0))", key, &ok); err != nil {
		return nil, fmt.Errorf("lock postgres: lock %s: %w", key, err)
	}
	if !ok {
		return nil, lock.ErrLocked
	}
	h := &held{l: l, key: key}
	l.held[key] = h
	h.timer = time.AfterFunc(max(ttl, time.Millisecond), func() {
		// An error means the connection, and with it the lock, is gone.
		_ = h.Unlock(context.Background())
	})
	return h, nil
}

// Unlock implements [lock.Lock].
func (h *held) Unlock(ctx context.Context) error {
	l := h.l
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held[h.key] != h {
		return nil // expired, or lost with the connection
	}
	h.timer.Stop()
	delete(l.held, h.key)
	var ok bool
	if err := l.query(ctx, "SELECT pg_advisory_unlock(hashtextextended($1, 0))", h.key, &ok); err != nil {
		return fmt.Errorf("lock postgres: unlock %s: %w", h.key, err)
	}
	return nil
}

// Close releases all locks and closes the connection. The Locker can be
// used again afterwards.
func (l *Locker) Close(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.drop(ctx)
}

// query runs sql on the lock connection, connecting first if needed. pgx
// closes a connection when a query is canceled, which would drop every lock,
// so the caller's ctx does not cancel it. If the query fails the state of
// the locks is unknown: the connection is closed, which frees them all. Call
// it with mu held.
func (l *Locker) query(ctx context.Context, sql, key string, ok *bool) error {
	qctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), queryTimeout)
	defer cancel()
	if l.conn != nil {
		idle := len(l.held) == 0
		err := l.conn.QueryRow(qctx, sql, key).Scan(ok)
		if err == nil {
			return nil
		}
		_ = l.drop(qctx)
		if !idle {
			return err
		}
		// The connection broke while nothing was locked (a restart of the
		// server, an idle timeout): nothing is lost, so connect again.
	}
	c, err := l.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	l.conn = c.Hijack()
	if err := l.conn.QueryRow(qctx, sql, key).Scan(ok); err != nil {
		_ = l.drop(qctx)
		return err
	}
	return nil
}

// drop closes the connection, which frees all locks. Call it with mu held.
func (l *Locker) drop(ctx context.Context) error {
	for _, h := range l.held {
		h.timer.Stop()
	}
	clear(l.held)
	if l.conn == nil {
		return nil
	}
	err := l.conn.Close(ctx)
	l.conn = nil
	return err
}
