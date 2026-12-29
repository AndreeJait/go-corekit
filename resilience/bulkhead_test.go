package resilience_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/resilience"
)

// T11.7: the limit is never exceeded (run with -race).
func TestBulkheadLimit(t *testing.T) {
	const limit = 5
	b := resilience.NewBulkhead(limit, time.Minute)
	var running, done atomic.Int32
	var mu sync.Mutex
	var most int32
	var wg sync.WaitGroup
	for range 200 {
		wg.Go(func() {
			err := b.Do(t.Context(), func(context.Context) error {
				n := running.Add(1)
				mu.Lock()
				most = max(most, n)
				mu.Unlock()
				time.Sleep(time.Millisecond)
				running.Add(-1)
				done.Add(1)
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if most != limit || done.Load() != 200 || b.Running() != 0 {
		t.Fatalf("most at once %d (want %d), done %d, still running %d", most, limit, done.Load(), b.Running())
	}
}

func TestBulkheadFull(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := resilience.NewBulkhead(1, 100*time.Millisecond)
		release := make(chan struct{})
		go func() { _ = b.Do(t.Context(), func(context.Context) error { <-release; return nil }) }()
		synctest.Wait()

		start := time.Now()
		err := b.Do(t.Context(), func(context.Context) error { t.Error("ran"); return nil })
		if !errors.Is(err, resilience.ErrFull) || errs.KindOf(err) != errs.Unavailable || time.Since(start) != 100*time.Millisecond {
			t.Fatalf("%v after %v", err, time.Since(start))
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
		defer cancel()
		if err := b.Do(ctx, func(context.Context) error { return nil }); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, resilience.ErrFull) {
			t.Fatalf("ctx: %v", err)
		}
		close(release)
		if err := b.Do(t.Context(), func(context.Context) error { return nil }); err != nil {
			t.Fatalf("after release: %v", err)
		}
	})
}

func TestBulkheadPanicFreesPlace(t *testing.T) {
	b := resilience.NewBulkhead(1, 0)
	func() {
		defer func() { _ = recover() }()
		_ = b.Do(t.Context(), func(context.Context) error { panic("x") })
	}()
	if err := b.Do(t.Context(), func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

func ExampleBulkhead() {
	b := resilience.NewBulkhead(1, 0)
	err := b.Do(context.Background(), func(ctx context.Context) error {
		// the only place is taken: a second call fails at once
		return b.Do(ctx, func(context.Context) error { return nil })
	})
	fmt.Println(errors.Is(err, resilience.ErrFull), errs.Message(err))
	// Output: true too busy, try again later
}
