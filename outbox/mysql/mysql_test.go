package mysql_test

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/AndreeJait/go-corekit/outbox"
	"github.com/AndreeJait/go-corekit/outbox/mysql"
	"github.com/AndreeJait/go-corekit/outbox/outboxtest"
	"github.com/AndreeJait/go-corekit/pubsub"
	"github.com/AndreeJait/go-corekit/pubsub/memory"
	mysqladapter "github.com/AndreeJait/go-corekit/sql/mysql"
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
	var c *tcmysql.MySQLContainer
	var err error
	for attempt := 1; attempt <= 2; attempt++ { // MySQL is slow to start and flaked once in H12
		if c, err = tcmysql.Run(ctx, "mysql:8.4",
			// The default 60 s is too short on slow disks (D17: MySQL is the
			// slowest). Both the outer deadline and the log wait need raising.
			testcontainers.WithWaitStrategyAndDeadline(3*time.Minute,
				wait.ForLog("port: 3306  MySQL Community Server").WithStartupTimeout(3*time.Minute)),
		); err == nil {
			break
		}
		log.Printf("start mysql (attempt %d): %v", attempt, err)
		_ = testcontainers.TerminateContainer(c)
	}
	if err != nil {
		log.Fatalf("start mysql: %v", err)
	}
	log.Printf("mysql ready in %s", time.Since(start).Round(time.Second))
	if dsn, err = c.ConnectionString(ctx); err != nil {
		log.Fatal(err)
	}
	code := m.Run()
	_ = testcontainers.TerminateContainer(c)
	os.Exit(code)
}

var tables atomic.Int64

func open(t *testing.T) *sql.DB {
	t.Helper()
	db, err := mysqladapter.Open(t.Context(), mysqladapter.Config{DSN: dsn})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// newStore opens a pool and a store on a fresh table.
func newStore(t *testing.T) (*mysql.Store, *sqldb.Manager) {
	t.Helper()
	txm := sqldb.NewManager(open(t))
	s := mysql.New(txm, mysql.WithTable(fmt.Sprint("outbox_", tables.Add(1))))
	if err := s.CreateTable(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s, txm
}

func TestSuite(t *testing.T) {
	outboxtest.Run(t, func(t *testing.T) (outbox.Store, sqldb.TxManager) { return newStore(t) })
}

// A real crash: commit, close the pool (the process dies), then a new
// process with a new pool and relay publishes the message.
func TestCrashAfterCommit(t *testing.T) {
	s, txm := newStore(t)
	table := fmt.Sprint("outbox_", tables.Load())
	err := txm.WithinTx(t.Context(), func(ctx context.Context) error {
		return outbox.NewPublisher(s).Publish(ctx, pubsub.Message{ID: "c1", Topic: "orders.created"})
	})
	if err != nil {
		t.Fatal(err)
	}
	restarted := mysql.New(sqldb.NewManager(open(t)), mysql.WithTable(table))
	if n, err := outbox.NewRelay(restarted, memory.New()).RelayOnce(t.Context()); err != nil || n != 1 {
		t.Fatalf("RelayOnce after restart = %d, %v", n, err)
	}
}

func TestSchema(t *testing.T) {
	if !strings.Contains(mysql.Schema, "`outbox`") || !strings.Contains(mysql.SchemaFor("a`b"), "`a``b`") {
		t.Fatal(mysql.Schema)
	}
}

func Example() {
	ctx := context.Background()
	db, err := mysqladapter.Open(ctx, mysqladapter.Config{DSN: os.Getenv("MYSQL_DSN")})
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	txm := sqldb.NewManager(db)
	store := mysql.New(txm) // table from mysql.Schema, created by a migration
	pub := outbox.NewPublisher(store)

	err = txm.WithinTx(ctx, func(ctx context.Context) error {
		// ... write the order with txm.DB(ctx) ...
		return pub.Publish(ctx, pubsub.Message{Topic: "orders.created", Payload: []byte(`{"id":1}`)})
	})
	fmt.Println(err)
	// main.go: a.Add("outbox-relay", outbox.NewRelay(store, kafkaPublisher))
}

func TestPending(t *testing.T) {
	s, _ := newStore(t)
	count := func() int64 {
		t.Helper()
		n, err := s.Pending(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(); n != 0 {
		t.Fatalf("Pending = %d on an empty table", n)
	}
	if err := s.Add(t.Context(), pubsub.Message{ID: "1", Topic: "a"}, pubsub.Message{ID: "2", Topic: "b"}, pubsub.Message{ID: "3", Topic: "a"}); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 3 {
		t.Fatalf("Pending = %d, want 3", n)
	}
	if _, err := s.Relay(t.Context(), 2, func(context.Context, []pubsub.Message) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 1 {
		t.Fatalf("Pending = %d after relaying 2, want 1", n)
	}
}
