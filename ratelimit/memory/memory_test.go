package memory

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/AndreeJait/go-corekit/ratelimit"
	"github.com/AndreeJait/go-corekit/ratelimit/ratelimittest"
)

func TestSuite(t *testing.T) {
	ratelimittest.Run(t, func(_ *testing.T, l ratelimit.Limit) ratelimit.Limiter { return New(l) })
}

func TestIdleKeysAreRemoved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := New(ratelimit.PerSecond(10))
		for i := range 1000 {
			_, _ = l.Allow(t.Context(), fmt.Sprint(i))
		}
		time.Sleep(2 * time.Second)
		_, _ = l.Allow(t.Context(), "new")
		if len(l.full) != 1 {
			t.Fatalf("%d keys kept, want 1", len(l.full))
		}
	})
}

// A steady caller gets the rate, exactly.
func TestRate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, ok := New(ratelimit.PerSecond(100).WithBurst(10)), 0
		for range 10_000 { // 1000 req/s for 10 s
			if r, _ := l.Allow(t.Context(), "k"); r.Allowed {
				ok++
			}
			time.Sleep(time.Millisecond)
		}
		if ok < 1008 || ok > 1010 {
			t.Fatalf("%d allowed in 10 s, want 1000 + burst 10", ok)
		}
	})
}

func TestBadLimitPanics(t *testing.T) {
	for _, l := range []ratelimit.Limit{{}, {Rate: 1}, {Rate: 1, Per: 1, Burst: -1}, {Rate: 5, Per: time.Microsecond}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("New(%+v) did not panic", l)
				}
			}()
			New(l)
		}()
	}
}

func Example() {
	l := New(ratelimit.PerMinute(60).WithBurst(2))
	for range 3 {
		r, _ := l.Allow(context.Background(), "client-1")
		fmt.Println(r.Allowed, r.Remaining)
	}
	// Output:
	// true 1
	// true 0
	// false 0
}
