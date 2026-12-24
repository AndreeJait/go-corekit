package mysql_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/AndreeJait/go-corekit/sql/mysql"
	"github.com/AndreeJait/go-corekit/sqldb"
)

// dsn is the data source name of the test server, started once in TestMain.
var dsn string

func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		log.Print("-short: skipping integration tests (they need Docker)")
		os.Exit(0)
	}
	ctx := context.Background()
	start := time.Now()
	// MySQL is the slowest container to start (H12: 60-70 s, one cold-start
	// failure), so it gets one retry.
	var c *tcmysql.MySQLContainer
	var err error
	for attempt := 1; attempt <= 2; attempt++ {
		c, err = tcmysql.Run(ctx, "mysql:8.4",
			// The default 60 s is too short for a first boot on a busy host; both
			// the outer deadline and the log wait need raising (as in outbox/mysql).
			testcontainers.WithWaitStrategyAndDeadline(3*time.Minute,
				wait.ForLog("port: 3306  MySQL Community Server").WithStartupTimeout(3*time.Minute)))
		if err == nil {
			break
		}
		log.Printf("start mysql (attempt %d): %v", attempt, err)
		_ = testcontainers.TerminateContainer(c)
	}
	if err != nil {
		log.Fatalf("start mysql: %v", err)
	}
	log.Printf("mysql ready in %s", time.Since(start).Round(time.Second))
	dsn, err = c.ConnectionString(ctx)
	if err != nil {
		log.Fatal(err)
	}
	code := m.Run()
	_ = testcontainers.TerminateContainer(c)
	os.Exit(code)
}

// setup opens a pool and creates a fresh table named after the test.
func setup(t *testing.T) (*sql.DB, string) {
	t.Helper()
	db, err := mysql.Open(t.Context(), mysql.Config{DSN: dsn})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	table := "`" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "_")) + "`"
	if _, err := db.ExecContext(t.Context(), "CREATE TABLE "+table+" (v varchar(32) NOT NULL) ENGINE=InnoDB"); err != nil {
		t.Fatal(err)
	}
	return db, table
}

func insert(ctx context.Context, txm *sqldb.Manager, table, v string) error {
	_, err := txm.DB(ctx).ExecContext(ctx, "INSERT INTO "+table+" (v) VALUES (?)", v)
	return err
}

func rows(t *testing.T, db *sql.DB, table string) string {
	t.Helper()
	var s string
	err := db.QueryRowContext(t.Context(), "SELECT coalesce(group_concat(v ORDER BY v), '') FROM "+table).Scan(&s)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCommit(t *testing.T) {
	t.Parallel()
	db, table := setup(t)
	txm := sqldb.NewManager(db)
	err := txm.WithinTx(t.Context(), func(ctx context.Context) error {
		if err := insert(ctx, txm, table, "a"); err != nil {
			return err
		}
		return insert(ctx, txm, table, "b")
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := rows(t, db, table); got != "a,b" {
		t.Fatalf("rows = %q, want a,b", got)
	}
}

func TestErrorRollsBack(t *testing.T) {
	t.Parallel()
	db, table := setup(t)
	txm := sqldb.NewManager(db)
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
	if got := rows(t, db, table); got != "" {
		t.Fatalf("rows = %q, want none", got)
	}
}

func TestPanicRollsBack(t *testing.T) {
	t.Parallel()
	db, table := setup(t)
	txm := sqldb.NewManager(db)
	func() {
		defer func() { _ = recover() }()
		_ = txm.WithinTx(t.Context(), func(ctx context.Context) error {
			_ = insert(ctx, txm, table, "a")
			panic("oops")
		})
	}()
	if got := rows(t, db, table); got != "" {
		t.Fatalf("rows = %q, want none", got)
	}
}

func TestNestedJoinsOuter(t *testing.T) {
	t.Parallel()
	db, table := setup(t)
	txm := sqldb.NewManager(db)
	boom := errors.New("boom")
	err := txm.WithinTx(t.Context(), func(ctx context.Context) error {
		if err := insert(ctx, txm, table, "outer"); err != nil {
			return err
		}
		err := txm.WithinTx(ctx, func(ctx context.Context) error { return insert(ctx, txm, table, "inner") })
		if err != nil {
			return err
		}
		if got := rows(t, db, table); got != "" {
			t.Errorf("inner write visible before outer commit: %q", got)
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if got := rows(t, db, table); got != "" {
		t.Fatalf("rows = %q, want none", got)
	}
}

func TestParseTime(t *testing.T) {
	t.Parallel()
	db, _ := setup(t)
	var ts time.Time
	if err := db.QueryRowContext(t.Context(), "SELECT CAST('2026-12-10 10:00:00' AS DATETIME)").Scan(&ts); err != nil {
		t.Fatalf("scan DATETIME into time.Time: %v", err)
	}
	if ts.Year() != 2026 || ts.Hour() != 10 {
		t.Fatalf("ts = %v", ts)
	}
}

func TestOpenAppliesConfig(t *testing.T) {
	t.Parallel()
	db, err := mysql.Open(t.Context(), mysql.Config{DSN: dsn, MaxOpenConns: 3, ConnectTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if n := db.Stats().MaxOpenConnections; n != 3 {
		t.Fatalf("MaxOpenConnections = %d, want 3", n)
	}
	if err := mysql.Check(db)(t.Context()); err != nil {
		t.Fatalf("Check: %v", err)
	}
}

func TestOpenWithOpenDB(t *testing.T) {
	t.Parallel()
	var called bool
	db, err := mysql.Open(t.Context(), mysql.Config{DSN: dsn, MaxOpenConns: 4}, mysql.WithOpenDB(func(c driver.Connector) *sql.DB {
		called = true
		return sql.OpenDB(c)
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if !called {
		t.Fatal("Open did not use the openDB func")
	}
	if n := db.Stats().MaxOpenConnections; n != 4 {
		t.Fatalf("MaxOpenConnections = %d, want 4: pool settings not applied", n)
	}
}

func TestOpenErrors(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, dsn, want string }{
		{"BadDSN", "no-slash", "mysql: parse dsn"},
		{"Unreachable", "u:p@tcp(127.0.0.1:1)/db", "mysql: ping"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := mysql.Open(t.Context(), mysql.Config{DSN: tt.dsn, ConnectTimeout: time.Second})
			if err == nil || !strings.HasPrefix(err.Error(), tt.want) {
				t.Fatalf("err = %v, want prefix %q", err, tt.want)
			}
		})
	}
}

func Example() {
	ctx := context.Background()
	db, err := mysql.Open(ctx, mysql.Config{DSN: os.Getenv("MYSQL_DSN")})
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	txm := sqldb.NewManager(db)
	err = txm.WithinTx(ctx, func(ctx context.Context) error {
		// txm.DB(ctx) is the transaction: pass it to sqlc's New.
		if _, err := txm.DB(ctx).ExecContext(ctx, "INSERT INTO orders (id) VALUES (?)", 1); err != nil {
			return err
		}
		_, err := txm.DB(ctx).ExecContext(ctx, "INSERT INTO outbox (topic) VALUES (?)", "order.created")
		return err // nil commits both rows, an error rolls back both
	})
	fmt.Println(err)
}
