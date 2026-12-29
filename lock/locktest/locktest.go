// Package locktest is the shared test suite for [lock.Locker] adapters:
//
//	func TestSuite(t *testing.T) {
//		locktest.Run(t, func(t *testing.T) lock.Locker { return newLocker(t) })
//	}
//
// It uses real time and random keys, and takes about a second.
package locktest

import (
	"crypto/rand"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/lock"
)

// TTL is the short lock expiry used by the suite.
const TTL = 300 * time.Millisecond

// Run runs the Locker suite. newLocker is called once per sub-test.
func Run(t *testing.T, newLocker func(t *testing.T) lock.Locker) {
	tests := []struct {
		name string
		fn   func(t *testing.T, l lock.Locker, key string)
	}{
		{"FreeKeyLocks", lockFree},
		{"HeldKeyIsErrLocked", lockHeld},
		{"KeysAreSeparate", lockKeys},
		{"UnlockFrees", unlockFrees},
		{"TTLExpires", lockTTL},
		{"StaleUnlockKeepsNewOwner", staleUnlock},
		{"OneWinnerUnderRace", lockRace},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.fn(t, newLocker(t), "locktest:"+rand.Text())
		})
	}
}

func mustLock(t *testing.T, l lock.Locker, key string, ttl time.Duration) lock.Lock {
	t.Helper()
	lk, err := l.Lock(t.Context(), key, ttl)
	if err != nil {
		t.Fatalf("Lock(%q) = %v, want lock", key, err)
	}
	return lk
}

func wantLocked(t *testing.T, l lock.Locker, key string) {
	t.Helper()
	if _, err := l.Lock(t.Context(), key, TTL); !errors.Is(err, lock.ErrLocked) {
		t.Fatalf("Lock(%q) = %v, want ErrLocked", key, err)
	}
}

func lockFree(t *testing.T, l lock.Locker, key string) {
	mustLock(t, l, key, TTL)
}

func lockHeld(t *testing.T, l lock.Locker, key string) {
	mustLock(t, l, key, time.Minute)
	wantLocked(t, l, key)
}

func lockKeys(t *testing.T, l lock.Locker, key string) {
	mustLock(t, l, key+":a", time.Minute)
	mustLock(t, l, key+":b", time.Minute)
}

func unlockFrees(t *testing.T, l lock.Locker, key string) {
	lk := mustLock(t, l, key, time.Minute)
	if err := lk.Unlock(t.Context()); err != nil {
		t.Fatal(err)
	}
	mustLock(t, l, key, TTL)
}

func lockTTL(t *testing.T, l lock.Locker, key string) {
	mustLock(t, l, key, TTL)
	time.Sleep(TTL + 200*time.Millisecond)
	mustLock(t, l, key, TTL)
}

func staleUnlock(t *testing.T, l lock.Locker, key string) {
	old := mustLock(t, l, key, TTL)
	time.Sleep(TTL + 200*time.Millisecond)
	mustLock(t, l, key, time.Minute) // new owner
	if err := old.Unlock(t.Context()); err != nil {
		t.Fatalf("stale Unlock = %v, want nil", err)
	}
	wantLocked(t, l, key)
}

func lockRace(t *testing.T, l lock.Locker, key string) {
	var won atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			_, err := l.Lock(t.Context(), key, time.Minute)
			switch {
			case err == nil:
				won.Add(1)
			case !errors.Is(err, lock.ErrLocked):
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Fatalf("%d goroutines got the lock, want 1", won.Load())
	}
}
