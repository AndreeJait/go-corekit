// Package ratelimittest is the shared test suite for [ratelimit.Limiter]
// adapters:
//
//	func TestSuite(t *testing.T) {
//		ratelimittest.Run(t, func(t *testing.T, l ratelimit.Limit) ratelimit.Limiter { return newRedis(t, l) })
//	}
//
// It uses real time and random keys, and takes a few seconds.
package ratelimittest

import (
	"context"
	"crypto/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/ratelimit"
)

// Run runs the suite. newLimiter is called once per sub-test.
func Run(t *testing.T, newLimiter func(t *testing.T, l ratelimit.Limit) ratelimit.Limiter) {
	// Slow limits, so a busy test machine does not get requests back
	// between two calls.
	slow := ratelimit.PerMinute(5)

	t.Run("BurstThenRefused", func(t *testing.T) {
		t.Parallel()
		l, key := newLimiter(t, slow), key()
		for i := range 5 {
			r := allow(t, l, key)
			if !r.Allowed || r.Remaining != 4-i || r.Limit != 5 || r.RetryAfter != 0 {
				t.Fatalf("request %d: %+v", i+1, r)
			}
		}
		r := allow(t, l, key)
		if r.Allowed || r.Remaining != 0 {
			t.Fatalf("request 6: %+v, want refused", r)
		}
		between(t, "RetryAfter", r.RetryAfter, 10*time.Second, 12*time.Second)
		between(t, "ResetAfter", r.ResetAfter, 58*time.Second, time.Minute)
	})
	t.Run("BurstSmallerThanRate", func(t *testing.T) {
		t.Parallel()
		l, key := newLimiter(t, slow.WithBurst(1)), key()
		if r := allow(t, l, key); !r.Allowed || r.Limit != 1 {
			t.Fatalf("request 1: %+v", r)
		}
		if r := allow(t, l, key); r.Allowed {
			t.Fatalf("request 2: %+v, want refused", r)
		}
	})
	t.Run("KeysAreSeparate", func(t *testing.T) {
		t.Parallel()
		l, key := newLimiter(t, slow.WithBurst(1)), key()
		if !allow(t, l, key+"a").Allowed || !allow(t, l, key+"b").Allowed {
			t.Fatal("one key used the other's limit")
		}
	})
	t.Run("RetryAfterIsEnoughAndNeeded", func(t *testing.T) {
		t.Parallel()
		l, key := newLimiter(t, ratelimit.PerSecond(2).WithBurst(1)), key() // one per 500 ms
		allow(t, l, key)
		r := allow(t, l, key)
		if r.Allowed {
			t.Fatal("second request allowed")
		}
		time.Sleep(r.RetryAfter / 2)
		early := allow(t, l, key)
		if early.Allowed {
			t.Fatal("allowed after half of RetryAfter")
		}
		time.Sleep(early.RetryAfter + 2*time.Millisecond)
		if r := allow(t, l, key); !r.Allowed {
			t.Fatalf("refused after RetryAfter: %+v", r)
		}
	})
	t.Run("RefusedDoesNotCount", func(t *testing.T) {
		t.Parallel()
		l, key := newLimiter(t, slow.WithBurst(1)), key()
		allow(t, l, key)
		first := allow(t, l, key).RetryAfter
		for range 20 {
			allow(t, l, key)
		}
		if again := allow(t, l, key).RetryAfter; again > first {
			t.Fatalf("RetryAfter grew from %v to %v", first, again)
		}
	})
	t.Run("ExactUnderRace", func(t *testing.T) {
		t.Parallel()
		l, key := newLimiter(t, slow.WithBurst(20)), key()
		var ok atomic.Int32
		var wg sync.WaitGroup
		for range 100 {
			wg.Go(func() {
				if r, err := l.Allow(context.Background(), key); err != nil {
					t.Error(err)
				} else if r.Allowed {
					ok.Add(1)
				}
			})
		}
		wg.Wait()
		if ok.Load() != 20 {
			t.Fatalf("%d of 100 allowed, want 20", ok.Load())
		}
	})
}

func key() string { return "ratelimittest:" + rand.Text() }

func allow(t *testing.T, l ratelimit.Limiter, key string) ratelimit.Result {
	t.Helper()
	r, err := l.Allow(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func between(t *testing.T, what string, got, lo, hi time.Duration) {
	t.Helper()
	if got < lo || got > hi {
		t.Fatalf("%s = %v, want %v to %v", what, got, lo, hi)
	}
}
