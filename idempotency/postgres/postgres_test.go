package postgres_test

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/AndreeJait/go-corekit/idempotency"
	"github.com/AndreeJait/go-corekit/idempotency/idempotencytest"
	"github.com/AndreeJait/go-corekit/idempotency/postgres"
)

// pool is connected to the test server, started once in TestMain.
var pool *pgxpool.Pool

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
	url, err := c.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		log.Fatal(err)
	}
	if pool, err = pgxpool.New(ctx, url); err != nil {
		log.Fatal(err)
	}
	if err := postgres.New(pool).CreateTable(ctx); err != nil {
		log.Fatal(err)
	}
	code := m.Run()
	pool.Close()
	_ = testcontainers.TerminateContainer(c)
	os.Exit(code)
}

func TestSuite(t *testing.T) {
	idempotencytest.Run(t, func(*testing.T) idempotency.Store { return postgres.New(pool) })
}

func TestCustomTable(t *testing.T) {
	s := postgres.New(pool, postgres.WithTable("My Keys"))
	if err := s.CreateTable(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateTable(t.Context()); err != nil {
		t.Fatalf("CreateTable twice: %v", err)
	}
	idempotencytest.Run(t, func(*testing.T) idempotency.Store { return s })
}

func TestDeleteExpired(t *testing.T) {
	s := postgres.New(pool, postgres.WithTable("expiry_keys"))
	ctx := t.Context()
	if err := s.CreateTable(ctx); err != nil {
		t.Fatal(err)
	}
	_, _, _ = s.Claim(ctx, "short", time.Millisecond)
	_, _, _ = s.Claim(ctx, "long", time.Hour)
	time.Sleep(10 * time.Millisecond)
	n, err := s.DeleteExpired(ctx)
	if err != nil || n != 1 {
		t.Fatalf("DeleteExpired = %d, %v; want 1", n, err)
	}
	if _, claimed, _ := s.Claim(ctx, "long", time.Hour); claimed {
		t.Fatal("long key was deleted")
	}
}

func Example() {
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, os.Getenv("POSTGRES_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()

	store := postgres.New(pool) // table from postgres.Schema, created by a migration
	res, err := idempotency.Do(ctx, store, "pay:req-42", 24*time.Hour, func(context.Context) ([]byte, error) {
		return []byte(`{"charged":true}`), nil // runs once per key
	})
	fmt.Println(string(res), err)
}
