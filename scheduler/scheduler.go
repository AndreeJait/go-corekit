// Package scheduler is the port for jobs that run on a schedule, and for the
// lock that makes a job run once per tick when several instances of the
// service are running.
//
// scheduler/memory implements both in this module (an in-process scheduler
// and an in-process lock); the Redis lock for several instances is the
// scheduler/redis module. The shared suites are in scheduler/schedulertest.
package scheduler

import (
	"context"
	"errors"
	"time"
)

// Schedule gives the next run time after a given time.
// [Every] and [Cron] are the schedules all adapters support.
type Schedule interface {
	Next(after time.Time) time.Time
}

// Interval is a [Schedule] that ticks every Interval, aligned to multiples
// of it since the Unix epoch: Every(time.Minute) ticks at second 0 of every
// minute, on every instance. That alignment is what lets a [Locker] make
// several instances agree on a tick.
type Interval time.Duration

// Every returns an [Interval] schedule. Values below one millisecond are
// raised to one millisecond.
func Every(d time.Duration) Interval {
	return Interval(max(d, time.Millisecond))
}

// Next implements [Schedule].
func (i Interval) Next(after time.Time) time.Time {
	d := time.Duration(i)
	return after.Truncate(d).Add(d)
}

// Job is a named function with a schedule.
type Job struct {
	// Name identifies the job in logs and locks. Unique per scheduler.
	Name string
	// Schedule says when the job runs.
	Schedule Schedule
	// Run does the work. Its ctx is canceled when the scheduler stops.
	Run func(ctx context.Context) error
}

// Validate reports whether the job has a name, a schedule and a function.
func (j Job) Validate() error {
	switch {
	case j.Name == "":
		return errors.New("scheduler: job has no name")
	case j.Schedule == nil:
		return errors.New("scheduler: job " + j.Name + " has no schedule")
	case j.Run == nil:
		return errors.New("scheduler: job " + j.Name + " has no Run func")
	}
	return nil
}

// Scheduler runs jobs. It is an app.Component: Run blocks until ctx is
// canceled, waits for running jobs to return, and returns nil.
//
// A job never overlaps itself: a tick that comes while the job is still
// running is skipped. An error from a job is logged; it does not stop the
// scheduler or the job's later runs.
type Scheduler interface {
	// Add registers a job. Call it before Run.
	Add(job Job) error
	// Run runs the jobs until ctx is canceled.
	Run(ctx context.Context) error
}

// ErrLocked is returned by [Locker.Lock] when someone else holds the lock.
var ErrLocked = errors.New("scheduler: lock is held")

// Locker gives out locks that expire, shared by all instances of a service.
type Locker interface {
	// Lock takes the lock for key for at most ttl. It returns ErrLocked if
	// the lock is held by someone else.
	Lock(ctx context.Context, key string, ttl time.Duration) (Lock, error)
}

// Lock is a held lock.
type Lock interface {
	// Unlock releases the lock early. If the lock has already expired (and
	// maybe been taken by someone else), Unlock does nothing and returns nil.
	Unlock(ctx context.Context) error
}
