package postgres_test

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/AndreeJait/go-corekit/sql/postgres"
)

// url is the connection string of the test server, started once in TestMain.
var url string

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
	url, err = c.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		log.Fatal(err)
	}
	code := m.Run()
	_ = testcontainers.TerminateContainer(c)
	os.Exit(code)
}

// setup opens a pool and creates a fresh table named after the test.
func setup(t *testing.T, cfg postgres.Config) (*pgxpool.Pool, string) {
	t.Helper()
	cfg.URL = url
	pool, err := postgres.Open(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	table := pgx.Identifier{strings.ToLower(strings.ReplaceAll(t.Name(), "/", "_"))}.Sanitize()
	if _, err := pool.Exec(t.Context(), "CREATE TABLE "+table+" (v text NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	return pool, table
}

func insert(ctx context.Context, txm *postgres.TxManager, table, v string) error {
	_, err := txm.DB(ctx).Exec(ctx, "INSERT INTO "+table+" (v) VALUES ($1)", v)
	return err
}

func rows(t *testing.T, pool *pgxpool.Pool, table string) string {
	t.Helper()
	var s string
	err := pool.QueryRow(t.Context(), "SELECT coalesce(string_agg(v, ',' ORDER BY v), '') FROM "+table).Scan(&s)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCommit(t *testing.T) {
	t.Parallel()
	pool, table := setup(t, postgres.Config{})
	txm := postgres.NewTxManager(pool)
	err := txm.WithinTx(t.Context(), func(ctx context.Context) error {
		if !txm.InTx(ctx) {
			t.Error("no tx in ctx")
		}
		if err := insert(ctx, txm, table, "a"); err != nil {
			return err
		}
		return insert(ctx, txm, table, "b")
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := rows(t, pool, table); got != "a,b" {
		t.Fatalf("rows = %q, want a,b", got)
	}
}

func TestErrorRollsBack(t *testing.T) {
	t.Parallel()
	pool, table := setup(t, postgres.Config{})
	txm := postgres.NewTxManager(pool)
	boom := errors.New("boom")
	err := txm.WithinTx(t.Context(), func(ctx context.Context) error {
		if err := insert(ctx, txm, table, "a"); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if got := rows(t, pool, table); got != "" {
		t.Fatalf("rows = %q, want none", got)
	}
}

func TestPanicRollsBackAndRepanics(t *testing.T) {
	t.Parallel()
	pool, table := setup(t, postgres.Config{})
	txm := postgres.NewTxManager(pool)
	func() {
		defer func() {
			if r := recover(); r != "oops" {
				t.Fatalf("recover = %v, want oops", r)
			}
		}()
		_ = txm.WithinTx(t.Context(), func(ctx context.Context) error {
			_ = insert(ctx, txm, table, "a")
			panic("oops")
		})
	}()
	if got := rows(t, pool, table); got != "" {
		t.Fatalf("rows = %q, want none", got)
	}
}

func TestNestedJoinsOuter(t *testing.T) {
	t.Parallel()
	pool, table := setup(t, postgres.Config{})
	txm := postgres.NewTxManager(pool)
	boom := errors.New("boom")
	err := txm.WithinTx(t.Context(), func(ctx context.Context) error {
		err := txm.WithinTx(ctx, func(ctx context.Context) error { return insert(ctx, txm, table, "inner") })
		if err != nil {
			return err
		}
		// The inner call did not commit: other connections can't see its row yet.
		if got := rows(t, pool, table); got != "" {
			t.Errorf("inner write visible before outer commit: %q", got)
		}
		return boom // rolls back the inner write too
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if got := rows(t, pool, table); got != "" {
		t.Fatalf("rows = %q, want none", got)
	}
}

func TestNestedErrorRollsBackOuter(t *testing.T) {
	t.Parallel()
	pool, table := setup(t, postgres.Config{})
	txm := postgres.NewTxManager(pool)
	boom := errors.New("boom")
	err := txm.WithinTx(t.Context(), func(ctx context.Context) error {
		if err := insert(ctx, txm, table, "outer"); err != nil {
			return err
		}
		return txm.WithinTx(ctx, func(context.Context) error { return boom })
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if got := rows(t, pool, table); got != "" {
		t.Fatalf("rows = %q, want none", got)
	}
}

func TestOutsideTxUsesPool(t *testing.T) {
	t.Parallel()
	pool, table := setup(t, postgres.Config{})
	txm := postgres.NewTxManager(pool)
	ctx := t.Context()
	if txm.InTx(ctx) {
		t.Fatal("InTx outside WithinTx")
	}
	if txm.DB(ctx) != pool {
		t.Fatal("DB outside tx is not the pool")
	}
	if err := insert(ctx, txm, table, "a"); err != nil {
		t.Fatal(err)
	}
	if got := rows(t, pool, table); got != "a" {
		t.Fatalf("rows = %q, want a", got)
	}
}

func TestManagersDoNotShareTx(t *testing.T) {
	t.Parallel()
	pool, _ := setup(t, postgres.Config{})
	a, b := postgres.NewTxManager(pool), postgres.NewTxManager(pool)
	_ = a.WithinTx(t.Context(), func(ctx context.Context) error {
		if b.InTx(ctx) {
			t.Error("manager b sees manager a's transaction")
		}
		return nil
	})
}

func TestTxOptions(t *testing.T) {
	t.Parallel()
	pool, table := setup(t, postgres.Config{})
	txm := postgres.NewTxManager(pool, postgres.WithTxOptions(pgx.TxOptions{AccessMode: pgx.ReadOnly}))
	err := txm.WithinTx(t.Context(), func(ctx context.Context) error { return insert(ctx, txm, table, "a") })
	if err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("err = %v, want read-only transaction error", err)
	}
}

// A cancelled context must still roll back and give the connection back.
func TestCancelledContextReleasesConnection(t *testing.T) {
	t.Parallel()
	pool, table := setup(t, postgres.Config{MaxConns: 1})
	txm := postgres.NewTxManager(pool)
	ctx, cancel := context.WithCancel(t.Context())
	err := txm.WithinTx(ctx, func(ctx context.Context) error {
		if err := insert(ctx, txm, table, "a"); err != nil {
			return err
		}
		cancel()
		return ctx.Err()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	ctx, cancel = context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := txm.WithinTx(ctx, func(ctx context.Context) error { return insert(ctx, txm, table, "b") }); err != nil {
		t.Fatalf("second tx with MaxConns=1: %v", err)
	}
	if got := rows(t, pool, table); got != "b" {
		t.Fatalf("rows = %q, want b", got)
	}
}

func TestOpenAppliesConfig(t *testing.T) {
	t.Parallel()
	pool, err := postgres.Open(t.Context(), postgres.Config{
		URL: url, MaxConns: 3, MinConns: 1, MaxConnLifetime: time.Minute, MaxConnIdleTime: time.Second, ConnectTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	c := pool.Config()
	if c.MaxConns != 3 || c.MinConns != 1 || c.MaxConnLifetime != time.Minute ||
		c.MaxConnIdleTime != time.Second || c.ConnConfig.ConnectTimeout != time.Second {
		t.Fatalf("config not applied: %+v", c)
	}
	if err := postgres.Check(pool)(t.Context()); err != nil {
		t.Fatalf("Check: %v", err)
	}
}

// countTracer counts the queries it sees.
type countTracer struct{ queries atomic.Int32 }

func (c *countTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.queries.Add(1)
	return ctx
}

func (*countTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestOpenWithTracer(t *testing.T) {
	t.Parallel()
	tr := &countTracer{}
	pool, err := postgres.Open(t.Context(), postgres.Config{URL: url}, postgres.WithTracer(tr))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var one int
	if err := pool.QueryRow(t.Context(), "SELECT 1").Scan(&one); err != nil {
		t.Fatal(err)
	}
	if tr.queries.Load() == 0 {
		t.Fatal("tracer saw no query")
	}
}

func TestOpenErrors(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, url, want string }{
		{"BadURL", "postgres://%zz", "postgres: parse url"},
		{"Unreachable", "postgres://u:p@127.0.0.1:1/db?sslmode=disable", "postgres: ping"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := postgres.Open(t.Context(), postgres.Config{URL: tt.url, ConnectTimeout: time.Second})
			if err == nil || !strings.HasPrefix(err.Error(), tt.want) {
				t.Fatalf("err = %v, want prefix %q", err, tt.want)
			}
		})
	}
}

func Example() {
	ctx := context.Background()
	pool, err := postgres.Open(ctx, postgres.Config{URL: os.Getenv("POSTGRES_URL")})
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()

	txm := postgres.NewTxManager(pool)
	err = txm.WithinTx(ctx, func(ctx context.Context) error {
		// txm.DB(ctx) is the transaction: pass it to sqlc's New.
		_, err := txm.DB(ctx).Exec(ctx, "INSERT INTO orders (id) VALUES ($1)", 1)
		if err != nil {
			return err
		}
		_, err = txm.DB(ctx).Exec(ctx, "INSERT INTO outbox (topic) VALUES ($1)", "order.created")
		return err // nil commits both rows, an error rolls back both
	})
	fmt.Println(err)
}
