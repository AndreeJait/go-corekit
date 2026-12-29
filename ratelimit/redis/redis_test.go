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

	"github.com/AndreeJait/go-corekit/ratelimit"
	"github.com/AndreeJait/go-corekit/ratelimit/ratelimittest"
	"github.com/AndreeJait/go-corekit/ratelimit/redis"
)

// opt points at the test server, started once in TestMain.
var opt *goredis.Options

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
	if opt, err = goredis.ParseURL(uri); err != nil {
		log.Fatal(err)
	}
	code := m.Run()
	_ = testcontainers.TerminateContainer(c)
	os.Exit(code)
}

func newClient(t *testing.T) *goredis.Client {
	c := goredis.NewClient(opt)
	t.Cleanup(func() { c.Close() })
	return c
}

func TestSuite(t *testing.T) {
	ratelimittest.Run(t, func(t *testing.T, l ratelimit.Limit) ratelimit.Limiter {
		return redis.New(newClient(t), l)
	})
}

func TestInstancesShareTheLimit(t *testing.T) {
	limit := ratelimit.PerMinute(3)
	ok := 0
	for range 3 {
		l := redis.New(newClient(t), limit)
		for range 3 {
			r, err := l.Allow(t.Context(), "shared")
			if err != nil {
				t.Fatal(err)
			}
			if r.Allowed {
				ok++
			}
		}
	}
	if ok != 3 {
		t.Fatalf("%d allowed across 3 instances, want 3", ok)
	}
}

func TestPrefixAndExpiry(t *testing.T) {
	c := newClient(t)
	l := redis.New(c, ratelimit.PerSecond(10), redis.WithPrefix("login:"))
	if _, err := l.Allow(t.Context(), "k"); err != nil {
		t.Fatal(err)
	}
	if ttl := c.PTTL(t.Context(), "login:k").Val(); ttl <= 0 || ttl > 100*time.Millisecond {
		t.Fatalf("ttl = %v, want up to 100ms", ttl)
	}
}

func TestRedisDownIsAnError(t *testing.T) {
	c := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:1", DialTimeout: 100 * time.Millisecond, MaxRetries: -1})
	defer c.Close()
	if r, err := redis.New(c, ratelimit.PerSecond(1)).Allow(t.Context(), "k"); err == nil || r.Allowed {
		t.Fatalf("%+v, %v", r, err)
	}
}

func Example() {
	client := goredis.NewClient(&goredis.Options{Addr: opt.Addr})
	defer client.Close()

	l := redis.New(client, ratelimit.PerMinute(2), redis.WithPrefix("example:"))
	for range 3 {
		r, err := l.Allow(context.Background(), "client-1")
		fmt.Println(r.Allowed, r.Remaining, err)
	}
	// Output:
	// true 1 <nil>
	// true 0 <nil>
	// false 0 <nil>
}
