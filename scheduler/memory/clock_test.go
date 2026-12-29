package memory_test

import (
	"context"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/clock"
	"github.com/AndreeJait/go-corekit/scheduler"
	"github.com/AndreeJait/go-corekit/scheduler/memory"
)

// T11.8: a fake clock drives a daily job through a week.
func TestFakeClock(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	c := clock.NewFake(start)
	s := memory.NewScheduler(memory.WithClock(c))
	ran := make(chan time.Time)
	if err := s.Add(scheduler.Job{Name: "daily", Schedule: scheduler.Every(24 * time.Hour), Run: func(context.Context) error {
		ran <- c.Now()
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error)
	go func() { done <- s.Run(ctx) }()
	for day := 1; day <= 7; day++ {
		if err := c.WaitForTimers(t.Context(), 1); err != nil {
			t.Fatal(err)
		}
		c.Advance(24 * time.Hour)
		if at := <-ran; !at.Equal(start.AddDate(0, 0, day)) {
			t.Fatalf("day %d ran at %v", day, at)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
