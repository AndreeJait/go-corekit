package resilience

import (
	"context"
	"errors"
	"time"

	"github.com/AndreeJait/go-corekit/errs"
)

// ErrFull is in the chain of the error [Bulkhead.Do] returns when it has no
// room for a call.
var ErrFull = errors.New("resilience: bulkhead is full")

// Bulkhead limits how many calls run at the same time, so one slow
// dependency cannot use up all goroutines or connections of a service. It
// is safe for concurrent use. Create one per dependency with [NewBulkhead].
type Bulkhead struct {
	slots   chan struct{}
	maxWait time.Duration
}

// NewBulkhead returns a Bulkhead that runs at most maxConcurrent calls. A
// call that finds no room waits up to maxWait for one; 0 means it fails at
// once. It panics if maxConcurrent is not positive.
func NewBulkhead(maxConcurrent int, maxWait time.Duration) *Bulkhead {
	if maxConcurrent <= 0 {
		panic("resilience: NewBulkhead: maxConcurrent must be positive")
	}
	return &Bulkhead{slots: make(chan struct{}, maxConcurrent), maxWait: maxWait}
}

// Do runs fn when there is room. If there is none within the maximum wait,
// fn is not run and Do returns an [errs.Unavailable] error that matches
// [ErrFull]. If ctx ends while waiting, Do returns ctx.Err(). A panic in fn
// frees its place and is passed on.
func (b *Bulkhead) Do(ctx context.Context, fn func(ctx context.Context) error) error {
	if err := b.acquire(ctx); err != nil {
		return err
	}
	defer func() { <-b.slots }()
	return fn(ctx)
}

// Running returns the number of calls running now, for metrics.
func (b *Bulkhead) Running() int { return len(b.slots) }

func (b *Bulkhead) acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case b.slots <- struct{}{}:
		return nil
	default:
	}
	full := errs.Wrap(ErrFull, errs.Unavailable, "too busy, try again later")
	if b.maxWait <= 0 {
		return full
	}
	t := time.NewTimer(b.maxWait)
	defer t.Stop()
	select {
	case b.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return full
	}
}
