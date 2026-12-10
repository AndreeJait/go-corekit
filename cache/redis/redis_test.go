package redis_test

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"github.com/testcontainers/testcontainers-go"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"

	"github.com/AndreeJait/go-corekit/cache"
	"github.com/AndreeJait/go-corekit/cache/cachetest"
	"github.com/AndreeJait/go-corekit/cache/redis"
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
	cachetest.Run(t, func(*testing.T) cache.Cache { return redis.New(client) })
}

func TestSuiteWithPrefix(t *testing.T) {
	cachetest.Run(t, func(*testing.T) cache.Cache { return redis.New(client, redis.WithPrefix("p:")) })
}

func TestPrefix(t *testing.T) {
	ctx := t.Context()
	c := redis.New(client, redis.WithPrefix("svc:"))
	if err := c.Set(ctx, "TestPrefix", []byte("v"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if v, err := client.Get(ctx, "svc:TestPrefix").Result(); err != nil || v != "v" {
		t.Fatalf("raw key svc:TestPrefix = %q, %v", v, err)
	}
}

func TestNegativeTTLNeverExpires(t *testing.T) {
	ctx := t.Context()
	c := redis.New(client)
	if err := c.Set(ctx, "TestNegativeTTL", []byte("v"), -time.Second); err != nil {
		t.Fatal(err)
	}
	if ttl := client.TTL(ctx, "TestNegativeTTL").Val(); ttl != -1 {
		t.Fatalf("TTL = %v, want -1 (no expiry)", ttl)
	}
}

func TestErrorsAreWrapped(t *testing.T) {
	closed := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
	_ = closed.Close()
	c := redis.New(closed)
	if _, err := c.Get(t.Context(), "k"); err == nil || errors.Is(err, cache.ErrNotFound) {
		t.Fatalf("Get on closed client: err = %v, want a non-NotFound error", err)
	}
	if err := redis.Check(closed)(t.Context()); err == nil {
		t.Fatal("Check on closed client: want error")
	}
	if err := redis.Check(client)(t.Context()); err != nil {
		t.Fatalf("Check: %v", err)
	}
}

func Example() {
	client := goredis.NewClient(&goredis.Options{Addr: os.Getenv("REDIS_ADDR")})
	defer client.Close()

	var c cache.Cache = redis.New(client, redis.WithPrefix("orders:"))
	ctx := context.Background()
	_ = c.Set(ctx, "1", []byte(`{"id":1}`), 10*time.Minute)

	v, err := c.Get(ctx, "1")
	fmt.Println(string(v), err)
}
