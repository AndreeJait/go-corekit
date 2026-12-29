// Package lock is the port for locks that expire, shared by all instances of
// a service: only one of them does the work.
//
//	l, err := locker.Lock(ctx, "import:customers", 5*time.Minute)
//	if errors.Is(err, lock.ErrLocked) {
//		return nil // another instance is on it
//	}
//	if err != nil {
//		return err
//	}
//	defer l.Unlock(context.WithoutCancel(ctx))
//
// lock/memory is for one process and tests. Across instances use
// scheduler/redis or the lock/postgres module. The shared suite is
// lock/locktest.
//
// A lock can end before the work does (its time is up, or the server
// restarts), so two holders can overlap for a moment. Use it to avoid double
// work, and make the work safe to run twice.
package lock

import (
	"context"
	"errors"
	"time"
)

// ErrLocked is returned by [Locker.Lock] when someone else holds the lock.
var ErrLocked = errors.New("lock: held by someone else")

// Locker gives out locks that expire.
type Locker interface {
	// Lock takes the lock for key for at most ttl, without waiting. It
	// returns ErrLocked if the lock is held by someone else.
	Lock(ctx context.Context, key string, ttl time.Duration) (Lock, error)
}

// Lock is a held lock.
type Lock interface {
	// Unlock releases the lock early. If the lock has already expired (and
	// maybe been taken by someone else), Unlock does nothing and returns nil.
	Unlock(ctx context.Context) error
}
