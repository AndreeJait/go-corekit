package redis_test

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"github.com/testcontainers/testcontainers-go"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"

	"github.com/AndreeJait/go-corekit/scheduler"
	"github.com/AndreeJait/go-corekit/scheduler/memory"
	"github.com/AndreeJait/go-corekit/scheduler/redis"
	"github.com/AndreeJait/go-corekit/scheduler/schedulertest"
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

// newClient is one connection pool, like one instance of a service has.
func newClient(t *testing.T) *goredis.Client {
	c := goredis.NewClient(opt)
	t.Cleanup(func() { c.Close() })
	return c
}

func TestLockerSuite(t *testing.T) {
	schedulertest.RunLocker(t, func(t *testing.T) scheduler.Locker { return redis.New(newClient(t)) })
}

// The scheduler suite with the Redis locker, each scheduler on its own client.
func TestSchedulerSuite(t *testing.T) {
	schedulertest.RunScheduler(t,
		func(_ *testing.T, l scheduler.Locker) scheduler.Scheduler {
			if l == nil {
				return memory.NewScheduler()
			}
			return memory.NewScheduler(memory.WithLocker(l))
		},
		func(t *testing.T) scheduler.Locker { return redis.New(newClient(t)) })
}

// T5.2: two instances, each with its own Redis client and started at a
// different moment, run the job once per tick.
func TestTwoInstancesOncePerTick(t *testing.T) {
	const interval = 200 * time.Millisecond
	var runs atomic.Int32
	ctx, cancel := context.WithTimeout(context.Background(), 10*interval+interval/2)
	defer cancel()
	var wg sync.WaitGroup
	for i := range 2 {
		s := memory.NewScheduler(memory.WithLocker(redis.New(newClient(t))))
		if err := s.Add(scheduler.Job{Name: "two-instances", Schedule: scheduler.Every(interval), Run: func(context.Context) error {
			runs.Add(1)
			return nil
		}}); err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			time.Sleep(time.Duration(i) * 70 * time.Millisecond)
			_ = s.Run(ctx)
		})
	}
	wg.Wait()
	if n := runs.Load(); n < 9 || n > 11 {
		t.Fatalf("runs = %d for ~10 ticks across 2 instances, want 9-11", n)
	}
}

func TestPrefix(t *testing.T) {
	c := newClient(t)
	l := redis.New(c, redis.WithPrefix("orders:"))
	lk, err := l.Lock(t.Context(), "TestPrefix", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if n := c.Exists(t.Context(), "orders:TestPrefix").Val(); n != 1 {
		t.Fatalf("prefixed key exists = %d", n)
	}
	if err := lk.Unlock(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := c.Exists(t.Context(), "orders:TestPrefix").Val(); n != 0 {
		t.Fatalf("key still there after Unlock")
	}
}

func TestRedisDownIsNotErrLocked(t *testing.T) {
	c := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:1", DialTimeout: 100 * time.Millisecond, MaxRetries: -1})
	defer c.Close()
	_, err := redis.New(c).Lock(t.Context(), "down", time.Second)
	if err == nil || errors.Is(err, scheduler.ErrLocked) {
		t.Fatalf("err = %v, want a connection error, not ErrLocked", err)
	}
}

func Example() {
	client := goredis.NewClient(&goredis.Options{Addr: opt.Addr})
	defer client.Close()

	s := memory.NewScheduler(memory.WithLocker(redis.New(client)))
	_ = s.Add(scheduler.Job{
		Name:     "expire-carts",
		Schedule: scheduler.Every(time.Minute),
		Run:      func(context.Context) error { return nil },
	})
	// In a service: a.Add("scheduler", s). Every instance runs the same
	// code; each tick runs on one of them.
}
