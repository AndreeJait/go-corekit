// Package health serves liveness and readiness endpoints.
//
// Liveness answers "is the process alive?" and never calls dependencies.
// Readiness answers "can it serve traffic now?" and runs every registered
// check (database ping, broker connection...) in parallel, each with its own
// timeout.
//
//	h := health.New()
//	h.Add("postgres", pool.Ping)
//	mux.Handle("GET /livez", h.LiveHandler())
//	mux.Handle("GET /readyz", h.ReadyHandler())
package health

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"
)

// DefaultTimeout is the per-check timeout used when none is set.
const DefaultTimeout = 2 * time.Second

// Status values in a [Report].
const (
	StatusUp   = "up"
	StatusDown = "down"
)

// CheckFunc reports whether a dependency is healthy. It should return soon
// after ctx is done.
type CheckFunc func(ctx context.Context) error

// Option configures [New].
type Option func(*Health)

// WithTimeout sets the timeout for each check. Default [DefaultTimeout].
func WithTimeout(d time.Duration) Option { return func(h *Health) { h.timeout = d } }

// Health holds readiness checks. It is safe for concurrent use.
type Health struct {
	timeout time.Duration

	mu     sync.RWMutex
	checks map[string]CheckFunc
}

// New returns a Health with no checks.
func New(opts ...Option) *Health {
	h := &Health{timeout: DefaultTimeout, checks: map[string]CheckFunc{}}
	for _, o := range opts {
		o(h)
	}
	return h
}

// Add registers a readiness check. A check with the same name is replaced.
func (h *Health) Add(name string, check CheckFunc) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.checks[name] = check
}

// Report is the result of [Health.Check], also the JSON body of the handlers.
type Report struct {
	Status string                 `json:"status"`
	Checks map[string]CheckResult `json:"checks,omitempty"`
}

// CheckResult is the result of one check.
type CheckResult struct {
	Status   string        `json:"status"`
	Error    string        `json:"error,omitempty"`
	Duration time.Duration `json:"duration_ns"`
}

// Failed returns the names of the checks that are down, sorted.
func (r Report) Failed() []string {
	var names []string
	for name, c := range r.Checks {
		if c.Status != StatusUp {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// ErrTimeout is the error of a check that did not finish in time.
var ErrTimeout = errors.New("health: check timed out")

// Check runs all checks in parallel and returns the report. A check that
// does not return within the timeout is reported down with [ErrTimeout],
// even if it ignores its context. A panicking check is reported down.
func (h *Health) Check(ctx context.Context) Report {
	h.mu.RLock()
	checks := make(map[string]CheckFunc, len(h.checks))
	for name, c := range h.checks {
		checks[name] = c
	}
	h.mu.RUnlock()

	rep := Report{Status: StatusUp, Checks: make(map[string]CheckResult, len(checks))}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for name, check := range checks {
		wg.Go(func() {
			res := h.run(ctx, check)
			mu.Lock()
			defer mu.Unlock()
			rep.Checks[name] = res
			if res.Status != StatusUp {
				rep.Status = StatusDown
			}
		})
	}
	wg.Wait()
	return rep
}

func (h *Health) run(ctx context.Context, check CheckFunc) CheckResult {
	ctx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()
	start := time.Now()
	done := make(chan error, 1) // buffered: a late check must not block forever
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- fmt.Errorf("panic: %v", r)
			}
		}()
		done <- check(ctx)
	}()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		err = ErrTimeout
	}
	res := CheckResult{Status: StatusUp, Duration: time.Since(start)}
	if err != nil {
		res.Status, res.Error = StatusDown, err.Error()
	}
	return res
}

// LiveHandler always answers 200 {"status":"up"}.
func (h *Health) LiveHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		write(w, http.StatusOK, Report{Status: StatusUp})
	})
}

// ReadyHandler runs the checks and answers 200 if all are up, or 503 with
// the failing check names and errors.
func (h *Health) ReadyHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rep := h.Check(r.Context())
		status := http.StatusOK
		if rep.Status != StatusUp {
			status = http.StatusServiceUnavailable
		}
		write(w, status, rep)
	})
}

func write(w http.ResponseWriter, status int, rep Report) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(rep)
}
