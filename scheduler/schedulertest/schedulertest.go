// Package schedulertest is the shared test suite for scheduler adapters:
// [RunLocker] for [scheduler.Locker] and [RunScheduler] for
// [scheduler.Scheduler].
//
//	func TestLocker(t *testing.T) {
//		schedulertest.RunLocker(t, func(t *testing.T) scheduler.Locker { return newRedisLocker(t) })
//	}
//
// The suites use real time and random key and job names; each takes a few
// seconds.
package schedulertest

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/lock/locktest"
	"github.com/AndreeJait/go-corekit/scheduler"
)

// TTL is the short lock expiry used by the suite.
const TTL = locktest.TTL

// RunLocker runs the Locker suite, which is [locktest.Run]. newLocker is
// called once per sub-test.
func RunLocker(t *testing.T, newLocker func(t *testing.T) scheduler.Locker) {
	locktest.Run(t, newLocker)
}

// Interval is the job interval used by RunScheduler.
const Interval = 200 * time.Millisecond

// RunScheduler runs the Scheduler suite. newScheduler is called for each
// scheduler the suite needs; locker is nil or a lock that must be used to
// run each tick once across schedulers.
func RunScheduler(t *testing.T, newScheduler func(t *testing.T, locker scheduler.Locker) scheduler.Scheduler, newLocker func(t *testing.T) scheduler.Locker) {
	t.Run("RunsOnSchedule", func(t *testing.T) {
		t.Parallel()
		var n atomic.Int32
		s := newScheduler(t, nil)
		add(t, s, scheduler.Job{Name: jobName(), Schedule: scheduler.Every(Interval), Run: count(&n)})
		runFor(t, s, 5*Interval+Interval/2)
		wantBetween(t, "runs", n.Load(), 4, 6)
	})
	t.Run("ErrorDoesNotStopJob", func(t *testing.T) {
		t.Parallel()
		var n atomic.Int32
		s := newScheduler(t, nil)
		add(t, s, scheduler.Job{Name: jobName(), Schedule: scheduler.Every(Interval), Run: func(context.Context) error {
			n.Add(1)
			return errors.New("job failed")
		}})
		runFor(t, s, 5*Interval+Interval/2)
		wantBetween(t, "runs", n.Load(), 4, 6)
	})
	t.Run("StopCancelsRunningJob", func(t *testing.T) {
		t.Parallel()
		canceled := make(chan struct{})
		s := newScheduler(t, nil)
		add(t, s, scheduler.Job{Name: jobName(), Schedule: scheduler.Every(Interval), Run: func(ctx context.Context) error {
			<-ctx.Done()
			close(canceled)
			return ctx.Err()
		}})
		runFor(t, s, 2*Interval)
		select {
		case <-canceled:
		default:
			t.Fatal("Run returned before the running job saw ctx canceled")
		}
	})
	t.Run("RejectsInvalidJob", func(t *testing.T) {
		t.Parallel()
		s := newScheduler(t, nil)
		run := func(context.Context) error { return nil }
		for _, j := range []scheduler.Job{
			{Schedule: scheduler.Every(Interval), Run: run},
			{Name: "x", Run: run},
			{Name: "x", Schedule: scheduler.Every(Interval)},
		} {
			if err := s.Add(j); err == nil {
				t.Errorf("Add(%+v) = nil, want error", j)
			}
		}
	})
	if newLocker == nil {
		return
	}
	t.Run("LockerRunsEachTickOnce", func(t *testing.T) {
		t.Parallel()
		var n atomic.Int32
		l := newLocker(t)
		name := jobName()
		var wg sync.WaitGroup
		for range 3 {
			s := newScheduler(t, l)
			add(t, s, scheduler.Job{Name: name, Schedule: scheduler.Every(Interval), Run: count(&n)})
			wg.Go(func() { runFor(t, s, 5*Interval+Interval/2) })
		}
		wg.Wait()
		wantBetween(t, "runs across 3 schedulers", n.Load(), 4, 6)
	})
}

func jobName() string { return "job-" + rand.Text()[:8] }

func count(n *atomic.Int32) func(context.Context) error {
	return func(context.Context) error { n.Add(1); return nil }
}

func add(t *testing.T, s scheduler.Scheduler, j scheduler.Job) {
	t.Helper()
	if err := s.Add(j); err != nil {
		t.Fatal(err)
	}
}

// runFor runs s for d and checks that Run returns nil soon after.
func runFor(t *testing.T, s scheduler.Scheduler, d time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run = %v, want nil", err)
		}
	case <-time.After(d + 5*time.Second):
		t.Error("Run did not return after ctx was canceled")
	}
}

func wantBetween(t *testing.T, what string, got int32, lo, hi int32) {
	t.Helper()
	if got < lo || got > hi {
		t.Fatalf("%s = %d, want %d to %d", what, got, lo, hi)
	}
}
