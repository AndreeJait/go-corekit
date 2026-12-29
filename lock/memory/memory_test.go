package memory_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/clock"
	"github.com/AndreeJait/go-corekit/lock"
	"github.com/AndreeJait/go-corekit/lock/locktest"
	"github.com/AndreeJait/go-corekit/lock/memory"
)

func TestSuite(t *testing.T) {
	locktest.Run(t, func(*testing.T) lock.Locker { return memory.New() })
}

func TestFakeClock(t *testing.T) {
	c := clock.NewFake(time.Unix(0, 0))
	l := memory.New(memory.WithClock(c))
	for i, step := range []struct {
		wait   time.Duration
		locked bool
	}{{0, false}, {59 * time.Minute, true}, {time.Minute, false}} {
		c.Advance(step.wait)
		if _, err := l.Lock(t.Context(), "k", time.Hour); errors.Is(err, lock.ErrLocked) != step.locked {
			t.Fatalf("step %d: %v", i, err)
		}
	}
}

func Example() {
	ctx := context.Background()
	locker := memory.New()
	l, err := locker.Lock(ctx, "import:customers", time.Minute)
	fmt.Println(err)
	_, err = locker.Lock(ctx, "import:customers", time.Minute)
	fmt.Println(errors.Is(err, lock.ErrLocked))
	_ = l.Unlock(ctx)
	// Output:
	// <nil>
	// true
}
