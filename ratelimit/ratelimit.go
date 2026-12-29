// Package ratelimit is the port for limiting how often a key (a client, a
// user, an API key) may do something.
//
//	l := memory.New(ratelimit.PerMinute(60))
//	mux := httpx.Chain(api, httpx.RateLimit(l)) // by client IP; 429 when over
//
// ratelimit/memory counts in this process, so with three instances a client
// gets three times the limit. The ratelimit/redis module shares one limit
// between all instances. The shared suite is ratelimit/ratelimittest.
//
// All limiters use GCRA: a key may use Burst requests at once, and gets
// them back evenly, one every Per/Rate. There is no window whose edge lets
// a client send twice the limit.
package ratelimit

import (
	"context"
	"errors"
	"time"
)

// Limit is how many requests a key may make.
type Limit struct {
	// Rate is the number of requests allowed per Per.
	Rate int
	// Per is the period of Rate.
	Per time.Duration
	// Burst is the number of requests allowed at once after a quiet time.
	// 0 means Rate.
	Burst int
}

// PerSecond returns a limit of n requests per second with a burst of n.
func PerSecond(n int) Limit { return Limit{Rate: n, Per: time.Second} }

// PerMinute returns a limit of n requests per minute with a burst of n.
func PerMinute(n int) Limit { return Limit{Rate: n, Per: time.Minute} }

// WithBurst returns l with another burst.
func (l Limit) WithBurst(n int) Limit { l.Burst = n; return l }

// Size is the largest number of requests allowed at once: Burst, or Rate if
// Burst is 0.
func (l Limit) Size() int {
	if l.Burst == 0 {
		return l.Rate
	}
	return l.Burst
}

// Interval is the time after which one request is given back.
func (l Limit) Interval() time.Duration { return l.Per / time.Duration(l.Rate) }

// Validate reports whether the limit makes sense. The interval must be at
// least a microsecond.
func (l Limit) Validate() error {
	if l.Rate <= 0 || l.Per <= 0 || l.Burst < 0 {
		return errors.New("ratelimit: Rate and Per must be positive and Burst not negative")
	}
	if l.Interval() < time.Microsecond {
		return errors.New("ratelimit: more than one request per microsecond")
	}
	return nil
}

// Result is the answer for one request.
type Result struct {
	// Allowed says whether the request may go on. A refused request does
	// not count against the limit.
	Allowed bool
	// Limit is the most requests allowed at once ([Limit.Size]).
	Limit int
	// Remaining is how many more requests would be allowed right now.
	Remaining int
	// RetryAfter is how long to wait until a request is allowed. 0 if
	// Allowed.
	RetryAfter time.Duration
	// ResetAfter is the time until the full burst is available again.
	ResetAfter time.Duration
}

// Limiter counts requests per key. It is safe for concurrent use.
type Limiter interface {
	// Allow counts one request for key and says whether it may go on. An
	// error means the limiter itself failed (for example Redis is down);
	// the caller decides whether to let the request through.
	Allow(ctx context.Context, key string) (Result, error)
}
