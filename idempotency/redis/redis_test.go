package redis_test

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"github.com/testcontainers/testcontainers-go"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"

	"github.com/AndreeJait/go-corekit/idempotency"
	"github.com/AndreeJait/go-corekit/idempotency/idempotencytest"
	"github.com/AndreeJait/go-corekit/idempotency/redis"
)

// client is connected to the test server, started once in TestMain.
var client *goredis.Client

func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		log.Print("-short: skipping integration tests (they need Docker)")
		os.Exit(0)
	}
	ctx := context.Background()
	c, err := tcredis.Run(ctx, "redis:7-alpine")
	if err != nil {
		log.Fatalf("start redis: %v", err)
	}
	uri, err := c.ConnectionString(ctx)
	if err != nil {
		log.Fatal(err)
	}
	opt, err := goredis.ParseURL(uri)
	if err != nil {
		log.Fatal(err)
	}
	client = goredis.NewClient(opt)
	code := m.Run()
	_ = client.Close()
	_ = testcontainers.TerminateContainer(c)
	os.Exit(code)
}

func TestSuite(t *testing.T) {
	idempotencytest.Run(t, func(*testing.T) idempotency.Store { return redis.New(client) })
}

func TestPrefix(t *testing.T) {
	ctx := t.Context()
	s := redis.New(client, redis.WithPrefix("svc:"))
	if _, claimed, err := s.Claim(ctx, "TestPrefix", time.Minute); err != nil || !claimed {
		t.Fatalf("Claim = %v, %v", claimed, err)
	}
	if n := client.Exists(ctx, "svc:TestPrefix").Val(); n != 1 {
		t.Fatal("key svc:TestPrefix not in redis")
	}
}

func TestReleaseOnMissingKey(t *testing.T) {
	if err := redis.New(client).Release(t.Context(), "never-claimed"); err != nil {
		t.Fatal(err)
	}
}

func Example() {
	client := goredis.NewClient(&goredis.Options{Addr: os.Getenv("REDIS_ADDR")})
	defer client.Close()

	store := redis.New(client)
	ctx := context.Background()
	res, err := idempotency.Do(ctx, store, "pay:req-42", 24*time.Hour, func(context.Context) ([]byte, error) {
		return []byte(`{"charged":true}`), nil // runs once per key
	})
	fmt.Println(string(res), err)
}
