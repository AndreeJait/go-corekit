// Package idempotencytest is the shared test suite for [idempotency.Store]
// adapters:
//
//	func TestSuite(t *testing.T) {
//		idempotencytest.Run(t, func(t *testing.T) idempotency.Store { return newRedisStore(t) })
//	}
//
// It uses random keys and real time (about one second).
package idempotencytest

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/idempotency"
)

// TTL is the short expiry used by the suite.
const TTL = 300 * time.Millisecond

// Run runs the suite. newStore is called once per sub-test.
func Run(t *testing.T, newStore func(t *testing.T) idempotency.Store) {
	tests := []struct {
		name string
		fn   func(t *testing.T, s idempotency.Store, key string)
	}{
		{"FirstClaimWins", firstClaim},
		{"DuplicateReturnsStoredResult", duplicate},
		{"InProgressWhileRunning", inProgress},
		{"ErrorReleasesKey", errorReleases},
		{"ClaimExpires", claimExpires},
		{"ResultExpires", resultExpires},
		{"ReleaseKeepsCompleted", releaseKeepsCompleted},
		{"EmptyResult", emptyResult},
		{"OneWinnerUnderRace", race},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.fn(t, newStore(t), "idempotencytest:"+rand.Text())
		})
	}
}

func claim(t *testing.T, s idempotency.Store, key string) (idempotency.Record, bool) {
	t.Helper()
	rec, ok, err := s.Claim(t.Context(), key, TTL)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	return rec, ok
}

func firstClaim(t *testing.T, s idempotency.Store, key string) {
	if _, ok := claim(t, s, key); !ok {
		t.Fatal("first Claim not claimed")
	}
	rec, ok := claim(t, s, key)
	if ok || rec.Done {
		t.Fatalf("second Claim: claimed=%v rec=%+v, want in-progress record", ok, rec)
	}
	if _, ok := claim(t, s, key+":other"); !ok {
		t.Fatal("other key not claimed")
	}
}

func duplicate(t *testing.T, s idempotency.Store, key string) {
	calls := 0
	fn := func(context.Context) ([]byte, error) { calls++; return []byte("result-1"), nil }
	for i := range 3 {
		res, err := idempotency.Do(t.Context(), s, key, time.Minute, fn)
		if err != nil || string(res) != "result-1" {
			t.Fatalf("call %d: %q, %v", i, res, err)
		}
	}
	if calls != 1 {
		t.Fatalf("fn ran %d times, want 1", calls)
	}
}

func inProgress(t *testing.T, s idempotency.Store, key string) {
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := idempotency.Do(context.Background(), s, key, time.Minute, func(context.Context) ([]byte, error) {
			close(started)
			<-release
			return []byte("x"), nil
		})
		done <- err
	}()
	<-started
	_, err := idempotency.Do(t.Context(), s, key, time.Minute, func(context.Context) ([]byte, error) {
		t.Error("fn ran while the first call was in progress")
		return nil, nil
	})
	close(release)
	if !errors.Is(err, idempotency.ErrInProgress) {
		t.Fatalf("err = %v, want ErrInProgress", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func errorReleases(t *testing.T, s idempotency.Store, key string) {
	boom := errors.New("boom")
	if _, err := idempotency.Do(t.Context(), s, key, time.Minute, func(context.Context) ([]byte, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	res, err := idempotency.Do(t.Context(), s, key, time.Minute, func(context.Context) ([]byte, error) { return []byte("ok"), nil })
	if err != nil || string(res) != "ok" {
		t.Fatalf("retry after error: %q, %v", res, err)
	}
}

func claimExpires(t *testing.T, s idempotency.Store, key string) {
	claim(t, s, key)
	time.Sleep(TTL + 200*time.Millisecond)
	if _, ok := claim(t, s, key); !ok {
		t.Fatal("claim did not expire")
	}
}

func resultExpires(t *testing.T, s idempotency.Store, key string) {
	claim(t, s, key)
	if err := s.Complete(t.Context(), key, []byte("r"), TTL); err != nil {
		t.Fatal(err)
	}
	if rec, ok := claim(t, s, key); ok || !rec.Done || string(rec.Result) != "r" {
		t.Fatalf("claimed=%v rec=%+v", ok, rec)
	}
	time.Sleep(TTL + 200*time.Millisecond)
	if _, ok := claim(t, s, key); !ok {
		t.Fatal("result did not expire")
	}
}

func releaseKeepsCompleted(t *testing.T, s idempotency.Store, key string) {
	claim(t, s, key)
	if err := s.Complete(t.Context(), key, []byte("r"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := s.Release(t.Context(), key); err != nil {
		t.Fatal(err)
	}
	if rec, ok := claim(t, s, key); ok || !rec.Done {
		t.Fatalf("Release removed a completed key: claimed=%v rec=%+v", ok, rec)
	}
}

func emptyResult(t *testing.T, s idempotency.Store, key string) {
	calls := 0
	for range 2 {
		res, err := idempotency.Do(t.Context(), s, key, time.Minute, func(context.Context) ([]byte, error) { calls++; return nil, nil })
		if err != nil || len(res) != 0 {
			t.Fatalf("%q, %v", res, err)
		}
	}
	if calls != 1 {
		t.Fatalf("fn ran %d times", calls)
	}
}

func race(t *testing.T, s idempotency.Store, key string) {
	var won atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			_, ok, err := s.Claim(t.Context(), key, time.Minute)
			if err != nil {
				t.Error(err)
			}
			if ok {
				won.Add(1)
			}
		})
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Fatalf("%d claims won, want 1", won.Load())
	}
}
