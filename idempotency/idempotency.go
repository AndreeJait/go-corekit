// Package idempotency makes an operation run once per key, even if the same
// request or message arrives several times (client retries, at-least-once
// delivery). Later calls with the same key get the stored result.
//
//	res, err := idempotency.Do(ctx, store, "pay:"+req.IdempotencyKey, 24*time.Hour,
//		func(ctx context.Context) ([]byte, error) {
//			return json.Marshal(charge(ctx, req))
//		})
//
// [Store] is the port; idempotency/memory implements it in this module, and
// Postgres and Redis stores live in their own modules. The shared suite is
// in idempotency/idempotencytest.
package idempotency

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ErrInProgress is returned by [Do] when another call with the same key is
// running now. Retry later.
var ErrInProgress = errors.New("idempotency: key is in progress")

// Record is the state of a key in a [Store].
type Record struct {
	// Done is false while the first call is still running.
	Done bool
	// Result is the stored result when Done.
	Result []byte
}

// Store keeps keys and results. Implementations are safe for concurrent use
// and Claim must be atomic: of many concurrent Claims on one key, exactly
// one gets claimed=true.
type Store interface {
	// Claim reserves key for ttl. If key is free (or expired), it is
	// reserved and claimed is true. Otherwise claimed is false and rec is
	// the existing record.
	Claim(ctx context.Context, key string, ttl time.Duration) (rec Record, claimed bool, err error)
	// Complete stores result for a claimed key and keeps it for ttl.
	Complete(ctx context.Context, key string, result []byte, ttl time.Duration) error
	// Release frees a claimed key that was not completed, so it can be tried again.
	Release(ctx context.Context, key string) error
}

// Do runs fn once per key and stores its result for ttl.
//
//   - First call: fn runs. On success the result is stored and returned. On
//     error the key is released, so a later call runs fn again.
//   - Call after a success: fn does not run; the stored result is returned.
//   - Call while the first is still running: returns [ErrInProgress].
//
// ttl also limits the claim: if the process dies while fn runs, the key is
// free again after ttl.
func Do(ctx context.Context, s Store, key string, ttl time.Duration, fn func(ctx context.Context) ([]byte, error)) ([]byte, error) {
	rec, claimed, err := s.Claim(ctx, key, ttl)
	if err != nil {
		return nil, fmt.Errorf("idempotency: claim %s: %w", key, err)
	}
	if !claimed {
		if rec.Done {
			return rec.Result, nil
		}
		return nil, ErrInProgress
	}
	result, err := fn(ctx)
	if err != nil {
		if rerr := s.Release(context.WithoutCancel(ctx), key); rerr != nil {
			return nil, errors.Join(err, fmt.Errorf("idempotency: release %s: %w", key, rerr))
		}
		return nil, err
	}
	if err := s.Complete(context.WithoutCancel(ctx), key, result, ttl); err != nil {
		return nil, fmt.Errorf("idempotency: complete %s: %w", key, err)
	}
	return result, nil
}
