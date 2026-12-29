// Package resilience protects calls to other services with a circuit breaker
// ([Breaker]) and a limit on calls at the same time ([Bulkhead]).
//
// [Breaker] is a circuit breaker: after a number of failures in a row it
// "opens" and rejects calls at once with [ErrOpen], so a slow or broken
// dependency is not hammered. After OpenTimeout it lets a few trial calls
// through ("half-open"); if they succeed it closes again, if one fails it
// opens again.
//
//	b := resilience.NewBreaker(resilience.BreakerSettings{FailureThreshold: 5})
//	err := b.Do(func() error { return client.Call(ctx) })
//	if errors.Is(err, resilience.ErrOpen) { ... }
//
// [Bulkhead] keeps one slow dependency from using up the whole service:
//
//	bh := resilience.NewBulkhead(20, 100*time.Millisecond)
//	err := bh.Do(ctx, func(ctx context.Context) error { return client.Call(ctx) })
package resilience

import (
	"errors"
	"sync"
	"time"
)

// ErrOpen is returned by [Breaker.Do] when the breaker rejects a call.
var ErrOpen = errors.New("resilience: circuit breaker is open")

// State is the state of a [Breaker].
type State int

// Breaker states.
const (
	Closed   State = iota // calls go through
	Open                  // calls are rejected
	HalfOpen              // a few trial calls go through
)

func (s State) String() string {
	switch s {
	case Closed:
		return "closed"
	case Open:
		return "open"
	case HalfOpen:
		return "half-open"
	}
	return "unknown"
}

// Defaults for the zero fields of [BreakerSettings].
const (
	DefaultFailureThreshold = 5
	DefaultOpenTimeout      = 30 * time.Second
	DefaultHalfOpenMax      = 1
)

// BreakerSettings configures a [Breaker]. Zero fields use the defaults.
type BreakerSettings struct {
	// FailureThreshold is the number of failures in a row that opens the breaker.
	FailureThreshold int
	// OpenTimeout is how long the breaker stays open before trial calls.
	OpenTimeout time.Duration
	// HalfOpenMax is the number of trial calls allowed at the same time in
	// half-open, and the number of successes needed to close.
	HalfOpenMax int
	// IsFailure decides which errors count as failures. Nil counts every
	// non-nil error. Return false for errors that are the caller's fault
	// (invalid input, not found) so they do not open the breaker.
	IsFailure func(error) bool
	// OnStateChange, if set, is called after each state change. It must not
	// call the breaker.
	OnStateChange func(from, to State)
}

// Breaker is a circuit breaker. It is safe for concurrent use.
type Breaker struct {
	s BreakerSettings

	mu        sync.Mutex
	state     State
	gen       uint64 // bumped on every state change
	failures  int
	openedAt  time.Time
	inFlight  int // trial calls running in half-open
	successes int // trial calls that succeeded in half-open
}

// NewBreaker returns a closed Breaker.
func NewBreaker(s BreakerSettings) *Breaker {
	if s.FailureThreshold <= 0 {
		s.FailureThreshold = DefaultFailureThreshold
	}
	if s.OpenTimeout <= 0 {
		s.OpenTimeout = DefaultOpenTimeout
	}
	if s.HalfOpenMax <= 0 {
		s.HalfOpenMax = DefaultHalfOpenMax
	}
	if s.IsFailure == nil {
		s.IsFailure = func(err error) bool { return err != nil }
	}
	return &Breaker{s: s}
}

// Do runs fn if the breaker allows it, and records the result. When the
// breaker rejects the call, fn is not run and Do returns [ErrOpen].
// A panic in fn counts as a failure and is passed on.
func (b *Breaker) Do(fn func() error) (err error) {
	gen, ok := b.allow()
	if !ok {
		return ErrOpen
	}
	failed := true
	defer func() { b.record(gen, !failed) }()
	err = fn()
	failed = b.s.IsFailure(err)
	return err
}

// State returns the current state.
func (b *Breaker) State() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == Open && time.Since(b.openedAt) >= b.s.OpenTimeout {
		return HalfOpen
	}
	return b.state
}

func (b *Breaker) allow() (gen uint64, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == Open && time.Since(b.openedAt) >= b.s.OpenTimeout {
		b.setState(HalfOpen)
		b.inFlight, b.successes = 0, 0
	}
	switch b.state {
	case Open:
		return 0, false
	case HalfOpen:
		if b.inFlight+b.successes >= b.s.HalfOpenMax {
			return 0, false
		}
		b.inFlight++
	}
	return b.gen, true
}

func (b *Breaker) record(gen uint64, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if gen != b.gen { // the call started in an earlier state
		return
	}
	if b.state == HalfOpen {
		b.inFlight--
		if !ok {
			b.trip()
			return
		}
		b.successes++
		if b.successes >= b.s.HalfOpenMax {
			b.failures = 0
			b.setState(Closed)
		}
		return
	}
	if ok {
		b.failures = 0
		return
	}
	b.failures++
	if b.failures >= b.s.FailureThreshold {
		b.trip()
	}
}

func (b *Breaker) trip() {
	b.openedAt, b.failures = time.Now(), 0
	b.setState(Open)
}

func (b *Breaker) setState(s State) {
	if b.state == s {
		return
	}
	from := b.state
	b.state = s
	b.gen++
	if b.s.OnStateChange != nil {
		b.s.OnStateChange(from, s)
	}
}
