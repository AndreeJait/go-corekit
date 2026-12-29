package postgres_test

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/AndreeJait/go-corekit/lock"
	"github.com/AndreeJait/go-corekit/lock/locktest"
	"github.com/AndreeJait/go-corekit/lock/postgres"
	"github.com/AndreeJait/go-corekit/scheduler"
	"github.com/AndreeJait/go-corekit/scheduler/memory"
	"github.com/AndreeJait/go-corekit/scheduler/schedulertest"
)

var dsn string

func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		log.Print("-short: skipping integration tests (they need Docker)")
		os.Exit(0)
	}
	ctx := context.Background()
	c, err := tcpostgres.Run(ctx, "postgres:17-alpine", tcpostgres.BasicWaitStrategies())
	if err != nil {
		log.Fatalf("start postgres: %v", err)
	}
	if dsn, err = c.ConnectionString(ctx, "sslmode=disable"); err != nil {
		log.Fatal(err)
	}
	code := m.Run()
	_ = testcontainers.TerminateContainer(c)
	os.Exit(code)
}

// newPool is one connection pool, like one instance of a service has.
func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	p, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

// newLocker is closed at the end of the test, so the server does not run
// out of connections.
func newLocker(t *testing.T) *postgres.Locker {
	l := postgres.New(newPool(t))
	t.Cleanup(func() { _ = l.Close(context.Background()) })
	return l
}

func TestSuite(t *testing.T) {
	locktest.Run(t, func(t *testing.T) lock.Locker { return newLocker(t) })
}

// instances takes turns between two lockers with their own pools, so the
// suite also checks the lock between processes, not only inside one.
type instances struct {
	l [2]lock.Locker
	n chan int
}

func (i *instances) Lock(ctx context.Context, key string, ttl time.Duration) (lock.Lock, error) {
	n := <-i.n
	i.n <- 1 - n
	return i.l[n].Lock(ctx, key, ttl)
}

func TestSuiteTwoInstances(t *testing.T) {
	locktest.Run(t, func(t *testing.T) lock.Locker {
		i := &instances{l: [2]lock.Locker{newLocker(t), newLocker(t)}, n: make(chan int, 1)}
		i.n <- 0
		return i
	})
}

func TestSchedulerSuite(t *testing.T) {
	schedulertest.RunScheduler(t,
		func(_ *testing.T, l scheduler.Locker) scheduler.Scheduler {
			if l == nil {
				return memory.NewScheduler()
			}
			return memory.NewScheduler(memory.WithLocker(l))
		},
		func(t *testing.T) scheduler.Locker { return newLocker(t) })
}

func TestUsesOneConnection(t *testing.T) {
	p := newPool(t)
	l := postgres.New(p, postgres.WithPrefix("one-conn:"))
	count := func() (n int) {
		if err := p.QueryRow(t.Context(), `SELECT count(DISTINCT pid) FROM pg_locks WHERE locktype = 'advisory'
			AND objid IN (SELECT (hashtextextended('one-conn:' || i, 0) & 4294967295)::bigint::oid FROM generate_series(0, 19) i)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for i := range 20 {
		if _, err := l.Lock(t.Context(), fmt.Sprint(i), time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(); n != 1 {
		t.Fatalf("%d connections for 20 locks, want 1", n)
	}
	if err := l.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range 50 { // the server notices the closed connection a moment later
		if count() == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n := count(); n != 0 {
		t.Fatal("Close did not free the locks")
	}
	if _, err := l.Lock(t.Context(), "0", time.Second); err != nil {
		t.Fatalf("Lock after Close: %v", err)
	}
}

// A lock that is held for long (the scheduler keeps one until the next tick,
// maybe a day) must not block the shutdown of the service.
func TestPoolCloseDoesNotWaitForLocks(t *testing.T) {
	p, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	l := postgres.New(p, postgres.WithPrefix("shutdown:"))
	if _, err := l.Lock(t.Context(), "daily", 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { p.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("pool.Close hangs while a lock is held")
	}
	_ = l.Close(t.Context())
}

func TestLostConnection(t *testing.T) {
	p, other := newPool(t), newPool(t)
	l := postgres.New(p, postgres.WithPrefix("lost:"))
	lk, err := l.Lock(t.Context(), "k", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Exec(t.Context(),
		"SELECT pg_terminate_backend(pid) FROM pg_locks WHERE locktype = 'advisory' AND pid <> pg_backend_pid() AND objid = (hashtextextended('lost:k', 0) & 4294967295)::bigint::oid"); err != nil {
		t.Fatal(err)
	}
	// Another instance can take the lock, and the old holder's Unlock does
	// not take it away.
	var second lock.Lock
	o := postgres.New(other, postgres.WithPrefix("lost:"))
	for range 50 {
		if second, err = o.Lock(t.Context(), "k", time.Minute); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if second == nil {
		t.Fatalf("lock was not freed: %v", err)
	}
	_ = lk.Unlock(t.Context()) // reports the broken connection
	if _, err := l.Lock(t.Context(), "k", time.Second); !errors.Is(err, lock.ErrLocked) {
		t.Fatalf("first instance after reconnect: %v, want ErrLocked", err)
	}
	if err := second.Unlock(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Lock(t.Context(), "k", time.Second); err != nil {
		t.Fatalf("first instance recovers: %v", err)
	}
}

// A canceled caller must not cost the other locks.
func TestCanceledContextKeepsLocks(t *testing.T) {
	l := postgres.New(newPool(t), postgres.WithPrefix("cancel:"))
	if _, err := l.Lock(t.Context(), "a", time.Minute); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	lk, err := l.Lock(ctx, "b", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := lk.Unlock(ctx); err != nil {
		t.Fatalf("Unlock with a canceled ctx: %v", err)
	}
	o := postgres.New(newPool(t), postgres.WithPrefix("cancel:"))
	if _, err := o.Lock(t.Context(), "a", time.Minute); !errors.Is(err, lock.ErrLocked) {
		t.Fatalf("a: %v, want ErrLocked", err)
	}
	if _, err := o.Lock(t.Context(), "b", time.Minute); err != nil {
		t.Fatalf("b: %v, want free", err)
	}
}

func TestPostgresDownIsNotErrLocked(t *testing.T) {
	p, err := pgxpool.New(t.Context(), "postgres://x:x@127.0.0.1:1/x?connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err := postgres.New(p).Lock(t.Context(), "k", time.Second); err == nil || errors.Is(err, lock.ErrLocked) {
		t.Fatalf("err = %v, want a connection error", err)
	}
}

func Example() {
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		panic(err)
	}
	defer pool.Close()

	locker := postgres.New(pool)
	defer func() { _ = locker.Close(ctx) }()
	l, err := locker.Lock(ctx, "import:customers", time.Minute)
	if errors.Is(err, lock.ErrLocked) {
		return // another instance is on it
	}
	if err != nil {
		panic(err)
	}
	fmt.Println("importing")
	_ = l.Unlock(ctx)
	// Output: importing
}
