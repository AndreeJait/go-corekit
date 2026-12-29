// Package retry calls a function again when it fails, waiting longer each
// time (exponential backoff with jitter).
//
//	err := retry.Do(ctx, retry.Policy{MaxAttempts: 5}, func(ctx context.Context) error {
//		return client.Send(ctx, msg)
//	})
//
// Errors marked with [Permanent] and context errors are never retried. Use
// Policy.RetryIf to choose which other errors are retried.
package retry

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/AndreeJait/go-corekit/clock"
)

// Defaults for the zero fields of [Policy].
const (
	DefaultMaxAttempts  = 3
	DefaultInitialDelay = 100 * time.Millisecond
	DefaultMaxDelay     = 10 * time.Second
	DefaultMultiplier   = 2.0
)

// Policy says how often and how long to retry. The zero value is usable:
// 3 attempts, 100 ms first wait, doubling, at most 10 s, no jitter.
type Policy struct {
	// MaxAttempts is the total number of calls, including the first.
	MaxAttempts int
	// InitialDelay is the wait before the second call.
	InitialDelay time.Duration
	// MaxDelay caps every wait.
	MaxDelay time.Duration
	// Multiplier grows the wait after each failure.
	Multiplier float64
	// Jitter, from 0 to 1, takes a random part off each wait so that many
	// clients do not retry at the same moment. 0.2 means each wait is 80–100%
	// of the computed delay.
	Jitter float64
	// RetryIf decides which errors are retried. Nil retries all errors.
	// Permanent and context errors are never retried, whatever it says.
	RetryIf func(error) bool
	// Clock waits between calls. Nil is the real clock; tests can use a
	// clock.Fake.
	Clock clock.Clock
}

// Delay returns the wait after the given failed attempt (1 = after the
// first call), before jitter.
func (p Policy) Delay(attempt int) time.Duration {
	p = p.withDefaults()
	d := float64(p.InitialDelay)
	for range attempt - 1 {
		d *= p.Multiplier
		if d >= float64(p.MaxDelay) {
			return p.MaxDelay
		}
	}
	return min(time.Duration(d), p.MaxDelay)
}

func (p Policy) withDefaults() Policy {
	if p.MaxAttempts <= 0 {
		p.MaxAttempts = DefaultMaxAttempts
	}
	if p.InitialDelay <= 0 {
		p.InitialDelay = DefaultInitialDelay
	}
	if p.MaxDelay <= 0 {
		p.MaxDelay = DefaultMaxDelay
	}
	if p.Multiplier < 1 {
		p.Multiplier = DefaultMultiplier
	}
	p.Jitter = min(max(p.Jitter, 0), 1)
	if p.Clock == nil {
		p.Clock = clock.Real()
	}
	return p
}

// Do calls fn until it succeeds, returns a non-retryable error, the attempts
// run out, or ctx is done.
//
// It returns nil on success, otherwise the last error of fn (errors.Is and
// errors.As still see through it). If ctx ended the retries, the error also
// matches ctx.Err().
func Do(ctx context.Context, p Policy, fn func(ctx context.Context) error) error {
	p = p.withDefaults()
	var err error
	for attempt := 1; ; attempt++ {
		if cerr := ctx.Err(); cerr != nil {
			return join(cerr, err)
		}
		err = fn(ctx)
		if err == nil {
			return nil
		}
		var pe *permanentError
		if errors.As(err, &pe) {
			return err
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		if p.RetryIf != nil && !p.RetryIf(err) {
			return err
		}
		if attempt >= p.MaxAttempts {
			return fmt.Errorf("retry: %d attempts: %w", attempt, err)
		}
		wait := p.Delay(attempt)
		if p.Jitter > 0 {
			wait -= time.Duration(rand.Float64() * p.Jitter * float64(wait))
		}
		t := p.Clock.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return join(ctx.Err(), err)
		case <-t.C():
		}
	}
}

func join(ctxErr, last error) error {
	if last == nil {
		return ctxErr
	}
	return fmt.Errorf("retry: %w (last error: %w)", ctxErr, last)
}

type permanentError struct{ err error }

func (e *permanentError) Error() string { return e.err.Error() }
func (e *permanentError) Unwrap() error { return e.err }

// Permanent marks err so that [Do] returns it at once without retrying.
// Permanent(nil) is nil.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return &permanentError{err}
}
