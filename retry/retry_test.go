package retry_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/AndreeJait/go-corekit/retry"
)

var errTemp = errors.New("temporary")

func TestRetriesUntilSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		start := time.Now()
		err := retry.Do(context.Background(), retry.Policy{MaxAttempts: 5, InitialDelay: time.Second}, func(context.Context) error {
			calls++
			if calls < 3 {
				return errTemp
			}
			return nil
		})
		if err != nil || calls != 3 {
			t.Fatalf("err=%v calls=%d", err, calls)
		}
		if waited := time.Since(start); waited != 3*time.Second { // 1s + 2s
			t.Fatalf("waited %v, want 3s", waited)
		}
	})
}

func TestStopsAfterMaxAttempts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		err := retry.Do(context.Background(), retry.Policy{MaxAttempts: 4}, func(context.Context) error {
			calls++
			return errTemp
		})
		if !errors.Is(err, errTemp) || calls != 4 {
			t.Fatalf("err=%v calls=%d", err, calls)
		}
	})
}

func TestNeverRetriesNonRetryable(t *testing.T) {
	notRetryable := errors.New("bad input")
	tests := []struct {
		name   string
		err    error
		policy retry.Policy
	}{
		{"permanent", retry.Permanent(notRetryable), retry.Policy{}},
		{"wrapped permanent", fmt.Errorf("call: %w", retry.Permanent(notRetryable)), retry.Policy{}},
		{"retry-if false", notRetryable, retry.Policy{RetryIf: func(err error) bool { return !errors.Is(err, notRetryable) }}},
		{"context canceled", fmt.Errorf("x: %w", context.Canceled), retry.Policy{}},
		{"deadline exceeded", context.DeadlineExceeded, retry.Policy{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			err := retry.Do(context.Background(), tt.policy, func(context.Context) error { calls++; return tt.err })
			if calls != 1 {
				t.Fatalf("calls = %d, want 1", calls)
			}
			if !errors.Is(err, tt.err) {
				t.Fatalf("err = %v, want %v", err, tt.err)
			}
		})
	}
	if retry.Permanent(nil) != nil {
		t.Fatal("Permanent(nil) != nil")
	}
}

func TestStopsOnContextCancelDuringWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		calls := 0
		start := time.Now()
		err := retry.Do(ctx, retry.Policy{MaxAttempts: 10, InitialDelay: time.Second}, func(context.Context) error {
			calls++
			return errTemp
		})
		if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, errTemp) {
			t.Fatalf("err = %v", err)
		}
		if calls != 2 || time.Since(start) != 1500*time.Millisecond {
			t.Fatalf("calls=%d after %v", calls, time.Since(start))
		}
	})
}

func TestCanceledBeforeStart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := retry.Do(ctx, retry.Policy{}, func(context.Context) error { t.Fatal("called"); return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestDelay(t *testing.T) {
	p := retry.Policy{InitialDelay: 100 * time.Millisecond, MaxDelay: time.Second, Multiplier: 3}
	want := []time.Duration{100 * time.Millisecond, 300 * time.Millisecond, 900 * time.Millisecond, time.Second, time.Second}
	for i, w := range want {
		if got := p.Delay(i + 1); got != w {
			t.Errorf("Delay(%d) = %v, want %v", i+1, got, w)
		}
	}
	if got := (retry.Policy{}).Delay(1000); got != retry.DefaultMaxDelay {
		t.Errorf("large attempt = %v", got)
	}
}

func TestJitterKeepsWaitInRange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for range 50 {
			start := time.Now()
			calls := 0
			_ = retry.Do(context.Background(), retry.Policy{MaxAttempts: 2, InitialDelay: time.Second, Jitter: 0.5}, func(context.Context) error {
				calls++
				return errTemp
			})
			if w := time.Since(start); w < 500*time.Millisecond || w > time.Second {
				t.Fatalf("wait %v outside [0.5s, 1s]", w)
			}
		}
	})
}

func Example() {
	attempts := 0
	send := func(context.Context) error {
		attempts++
		if attempts < 3 {
			return errors.New("connection reset")
		}
		return nil
	}

	p := retry.Policy{MaxAttempts: 5, InitialDelay: time.Millisecond, Jitter: 0.2}
	err := retry.Do(context.Background(), p, send)
	fmt.Println(err, attempts)
	// Output:
	// <nil> 3
}

func ExamplePermanent() {
	attempts := 0
	err := retry.Do(context.Background(), retry.Policy{}, func(context.Context) error {
		attempts++
		return retry.Permanent(errors.New("invalid request"))
	})
	fmt.Println(err, attempts)
	// Output:
	// invalid request 1
}
