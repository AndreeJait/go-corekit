package memory_test

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/scheduler"
	"github.com/AndreeJait/go-corekit/scheduler/memory"
	"github.com/AndreeJait/go-corekit/scheduler/schedulertest"
)

func quiet() memory.Option { return memory.WithLogger(slog.New(slog.DiscardHandler)) }

func TestLockerSuite(t *testing.T) {
	schedulertest.RunLocker(t, func(*testing.T) scheduler.Locker { return memory.NewLocker() })
}

func TestSchedulerSuite(t *testing.T) {
	schedulertest.RunScheduler(t,
		func(_ *testing.T, l scheduler.Locker) scheduler.Scheduler {
			if l == nil {
				return memory.NewScheduler(quiet())
			}
			return memory.NewScheduler(quiet(), memory.WithLocker(l))
		},
		func(*testing.T) scheduler.Locker { return memory.NewLocker() },
	)
}

func TestAddRules(t *testing.T) {
	s := memory.NewScheduler(quiet())
	j := scheduler.Job{Name: "a", Schedule: scheduler.Every(time.Hour), Run: func(context.Context) error { return nil }}
	if err := s.Add(j); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(j); err == nil {
		t.Error("duplicate name accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = s.Run(ctx)
	if err := s.Add(scheduler.Job{Name: "b", Schedule: j.Schedule, Run: j.Run}); err == nil {
		t.Error("Add after Run accepted")
	}
	if err := s.Run(ctx); err == nil {
		t.Error("second Run accepted")
	}
}

func TestPanicDoesNotStopScheduler(t *testing.T) {
	s := memory.NewScheduler(quiet())
	runs := make(chan struct{}, 10)
	_ = s.Add(scheduler.Job{Name: "p", Schedule: scheduler.Every(20 * time.Millisecond), Run: func(context.Context) error {
		runs <- struct{}{}
		panic("boom")
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_ = s.Run(ctx)
	if len(runs) < 3 {
		t.Fatalf("runs = %d", len(runs))
	}
}

func Example() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	s := memory.NewScheduler()
	_ = s.Add(scheduler.Job{
		Name:     "expire-carts",
		Schedule: scheduler.Every(10 * time.Millisecond),
		Run: func(context.Context) error {
			fmt.Println("expiring carts")
			cancel() // stop after one run, for the example
			return nil
		},
	})
	_ = s.Add(scheduler.Job{
		Name:     "daily-report",
		Schedule: scheduler.MustCron("0 6 * * *"), // 06:00 every day
		Run:      func(context.Context) error { return nil },
	})

	// In a service, s is an app component: a.Add("scheduler", s).
	_ = s.Run(ctx)
	// Output:
	// expiring carts
}
