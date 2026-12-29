package retry_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/clock"
	"github.com/AndreeJait/go-corekit/retry"
)

// T11.8: a fake clock drives the waits; the test takes no real time.
func TestFakeClock(t *testing.T) {
	c := clock.NewFake(time.Unix(0, 0))
	var at []time.Duration
	done := make(chan error)
	go func() {
		done <- retry.Do(t.Context(), retry.Policy{MaxAttempts: 4, InitialDelay: time.Hour, MaxDelay: 24 * time.Hour, Clock: c},
			func(context.Context) error {
				at = append(at, c.Now().Sub(time.Unix(0, 0)))
				return errors.New("down")
			})
	}()
	for _, d := range []time.Duration{1, 2, 4} {
		if err := c.WaitForTimers(t.Context(), 1); err != nil {
			t.Fatal(err)
		}
		c.Advance(d * time.Hour)
	}
	if err := <-done; err == nil {
		t.Fatal("want an error")
	}
	want := []time.Duration{0, time.Hour, 3 * time.Hour, 7 * time.Hour}
	if len(at) != len(want) || at[1] != want[1] || at[2] != want[2] || at[3] != want[3] {
		t.Fatalf("calls at %v, want %v", at, want)
	}
}
