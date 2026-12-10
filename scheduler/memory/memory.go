// Package memory implements the scheduler port in-process: [Scheduler] runs
// jobs with goroutines and timers, and [Locker] is a lock shared by the
// schedulers of one process.
//
// Scheduler is enough for a service with one instance. With several
// instances, give it a shared Locker (for example the Redis one) so each
// tick runs on one instance only. The memory Locker is for tests.
package memory

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/AndreeJait/go-corekit/scheduler"
)

var (
	_ scheduler.Scheduler = (*Scheduler)(nil)
	_ scheduler.Locker    = (*Locker)(nil)
)

// Option configures [NewScheduler].
type Option func(*Scheduler)

// WithLocker makes each tick run only on the instance that takes the lock
// "scheduler:<job>:<tick as unix milliseconds>". The lock is not released after the
// run; it expires at the next tick.
func WithLocker(l scheduler.Locker) Option { return func(s *Scheduler) { s.locker = l } }

// WithLogger sets the logger. Default slog.Default().
func WithLogger(l *slog.Logger) Option { return func(s *Scheduler) { s.log = l } }

// Scheduler runs jobs in this process. Create it with [NewScheduler].
type Scheduler struct {
	locker scheduler.Locker
	log    *slog.Logger

	mu      sync.Mutex
	jobs    []scheduler.Job
	started bool
}

// NewScheduler returns a Scheduler with no jobs.
func NewScheduler(opts ...Option) *Scheduler {
	s := &Scheduler{log: slog.Default()}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Add implements [scheduler.Scheduler].
func (s *Scheduler) Add(job scheduler.Job) error {
	if err := job.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return errors.New("scheduler: Add called after Run")
	}
	for _, j := range s.jobs {
		if j.Name == job.Name {
			return fmt.Errorf("scheduler: job %s added twice", job.Name)
		}
	}
	s.jobs = append(s.jobs, job)
	return nil
}

// Run implements [scheduler.Scheduler].
func (s *Scheduler) Run(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return errors.New("scheduler: Run called twice")
	}
	s.started = true
	jobs := s.jobs
	s.mu.Unlock()

	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Go(func() { s.loop(ctx, j) })
	}
	wg.Wait()
	return nil
}

func (s *Scheduler) loop(ctx context.Context, j scheduler.Job) {
	for {
		tick := j.Schedule.Next(time.Now())
		if tick.IsZero() {
			s.log.WarnContext(ctx, "job has no next run time; stopping it", "job", j.Name)
			return
		}
		t := time.NewTimer(time.Until(tick))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		s.runTick(ctx, j, tick)
	}
}

func (s *Scheduler) runTick(ctx context.Context, j scheduler.Job, tick time.Time) {
	log := s.log.With("job", j.Name, "tick", tick)
	if s.locker != nil {
		ttl := max(j.Schedule.Next(tick).Sub(tick), time.Millisecond)
		key := "scheduler:" + j.Name + ":" + strconv.FormatInt(tick.UnixMilli(), 10)
		if _, err := s.locker.Lock(ctx, key, ttl); err != nil {
			if !errors.Is(err, scheduler.ErrLocked) {
				log.ErrorContext(ctx, "job skipped: lock failed", "err", err)
			}
			return
		}
	}
	start := time.Now()
	if err := runSafe(ctx, j.Run); err != nil {
		log.ErrorContext(ctx, "job failed", "err", err, "duration", time.Since(start))
		return
	}
	log.DebugContext(ctx, "job done", "duration", time.Since(start))
}

func runSafe(ctx context.Context, fn func(context.Context) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return fn(ctx)
}

// Locker is an in-process [scheduler.Locker]. Create it with [NewLocker].
type Locker struct {
	mu    sync.Mutex
	locks map[string]held
}

type held struct {
	token     string
	expiresAt time.Time
}

// NewLocker returns an empty Locker.
func NewLocker() *Locker { return &Locker{locks: map[string]held{}} }

// Lock implements [scheduler.Locker].
func (l *Locker) Lock(_ context.Context, key string, ttl time.Duration) (scheduler.Lock, error) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if h, ok := l.locks[key]; ok && now.Before(h.expiresAt) {
		return nil, scheduler.ErrLocked
	}
	for k, h := range l.locks { // drop expired locks so the map stays small
		if !now.Before(h.expiresAt) {
			delete(l.locks, k)
		}
	}
	h := held{token: rand.Text(), expiresAt: now.Add(ttl)}
	l.locks[key] = h
	return &lock{l: l, key: key, token: h.token}, nil
}

type lock struct {
	l     *Locker
	key   string
	token string
}

func (k *lock) Unlock(context.Context) error {
	k.l.mu.Lock()
	defer k.l.mu.Unlock()
	if h, ok := k.l.locks[k.key]; ok && h.token == k.token {
		delete(k.l.locks, k.key)
	}
	return nil
}
