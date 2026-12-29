// Package memory is a [ratelimit.Limiter] in this process, for services with
// one instance and for tests. With several instances each one counts on its
// own; use the ratelimit/redis module to share the limit.
package memory

import (
	"context"
	"sync"
	"time"

	"github.com/AndreeJait/go-corekit/ratelimit"
)

var _ ratelimit.Limiter = (*Limiter)(nil)

// Limiter is an in-process [ratelimit.Limiter]. Create it with [New].
type Limiter struct {
	limit    ratelimit.Limit
	interval time.Duration
	window   time.Duration // interval * burst

	mu    sync.Mutex
	full  map[string]time.Time // when the key's burst is full again (GCRA's TAT)
	sweep time.Time            // next removal of idle keys
}

// New returns a Limiter that gives every key the same limit. It panics if
// the limit is not valid ([ratelimit.Limit.Validate]), so a wrong limit is
// found at start.
func New(limit ratelimit.Limit) *Limiter {
	if err := limit.Validate(); err != nil {
		panic(err)
	}
	return &Limiter{
		limit:    limit,
		interval: limit.Interval(),
		window:   limit.Interval() * time.Duration(limit.Size()),
		full:     map[string]time.Time{},
	}
}

// Allow implements [ratelimit.Limiter]. The error is always nil.
func (l *Limiter) Allow(_ context.Context, key string) (ratelimit.Result, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.removeIdle(now)

	full := l.full[key]
	if full.Before(now) {
		full = now
	}
	next := full.Add(l.interval)
	res := ratelimit.Result{Limit: l.limit.Size()}
	if wait := next.Sub(now) - l.window; wait > 0 {
		res.RetryAfter = wait
		res.ResetAfter = full.Sub(now)
		return res, nil
	}
	l.full[key] = next
	res.Allowed = true
	res.ResetAfter = next.Sub(now)
	res.Remaining = int((l.window - res.ResetAfter) / l.interval)
	return res, nil
}

// removeIdle drops keys whose burst is full again, once per window, so the
// map holds only clients seen lately.
func (l *Limiter) removeIdle(now time.Time) {
	if now.Before(l.sweep) {
		return
	}
	for k, full := range l.full {
		if !full.After(now) {
			delete(l.full, k)
		}
	}
	l.sweep = now.Add(max(l.window, time.Second))
}
