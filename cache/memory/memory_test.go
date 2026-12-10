package memory_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/cache"
	"github.com/AndreeJait/go-corekit/cache/cachetest"
	"github.com/AndreeJait/go-corekit/cache/memory"
)

func TestSuite(t *testing.T) {
	cachetest.Run(t, func(*testing.T) cache.Cache { return memory.New() })
}

func TestSweepRemovesExpired(t *testing.T) {
	c := memory.New()
	ctx := context.Background()
	for i := range 1000 {
		_ = c.Set(ctx, fmt.Sprint("old", i), []byte("x"), time.Nanosecond)
	}
	time.Sleep(time.Millisecond)
	for i := range 24 {
		_ = c.Set(ctx, fmt.Sprint("new", i), []byte("x"), 0)
	}
	if n := c.Len(); n != 24 {
		t.Fatalf("Len = %d, want 24 after sweep", n)
	}
}

func Example() {
	var c cache.Cache = memory.New()
	ctx := context.Background()

	_ = c.Set(ctx, "user:1", []byte(`{"name":"Ana"}`), 10*time.Minute)
	v, _ := c.Get(ctx, "user:1")
	fmt.Println(string(v))

	_, err := c.Get(ctx, "user:2")
	fmt.Println(errors.Is(err, cache.ErrNotFound))
	// Output:
	// {"name":"Ana"}
	// true
}
