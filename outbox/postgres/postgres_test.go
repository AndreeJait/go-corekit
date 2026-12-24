package postgres_test

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/AndreeJait/go-corekit/outbox"
	"github.com/AndreeJait/go-corekit/outbox/outboxtest"
	"github.com/AndreeJait/go-corekit/outbox/postgres"
	"github.com/AndreeJait/go-corekit/pubsub"
	"github.com/AndreeJait/go-corekit/pubsub/memory"
	pg "github.com/AndreeJait/go-corekit/sql/postgres"
	"github.com/AndreeJait/go-corekit/sqldb"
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
	if url, err = c.ConnectionString(ctx, "sslmode=disable"); err != nil {
		log.Fatal(err)
	}
	code := m.Run()
	_ = testcontainers.TerminateContainer(c)
	os.Exit(code)
}

var tables atomic.Int64

// newStore opens a pool and a store on a fresh table.
func newStore(t *testing.T) (*postgres.Store, *pg.TxManager) {
	t.Helper()
	pool, err := pg.Open(t.Context(), pg.Config{URL: url})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	txm := pg.NewTxManager(pool)
	s := postgres.New(txm, postgres.WithTable(fmt.Sprint("outbox_", tables.Add(1))))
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

	pool, err := pg.Open(t.Context(), pg.Config{URL: url})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	restarted := postgres.New(pg.NewTxManager(pool), postgres.WithTable(table))
	broker := memory.New()
	if n, err := outbox.NewRelay(restarted, broker).RelayOnce(t.Context()); err != nil || n != 1 {
		t.Fatalf("RelayOnce after restart = %d, %v", n, err)
	}
}

func TestSchema(t *testing.T) {
	if !strings.Contains(postgres.Schema, `"outbox"`) || !strings.Contains(postgres.SchemaFor("x"), `"x"`) {
		t.Fatal(postgres.Schema)
	}
}

func Example() {
	ctx := context.Background()
	pool, err := pg.Open(ctx, pg.Config{URL: os.Getenv("POSTGRES_URL")})
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()

	txm := pg.NewTxManager(pool)
	store := postgres.New(txm) // table from postgres.Schema, created by a migration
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
