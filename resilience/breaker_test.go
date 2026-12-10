package resilience_test

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/resilience"
)

// The first seven tests are the H13 suite that the breaker was checked
// against (same behaviour as sony/gobreaker v2).

const (
	threshold = 3
	maxReq    = 2
	timeout   = 50 * time.Millisecond
)

var errBoom = errors.New("boom")

func newBreaker() *resilience.Breaker {
	return resilience.NewBreaker(resilience.BreakerSettings{FailureThreshold: threshold, OpenTimeout: timeout, HalfOpenMax: maxReq})
}

func fail() error { return errBoom }
func ok() error   { return nil }

func trip(b *resilience.Breaker) {
	for range threshold {
		_ = b.Do(fail)
	}
}

func rejected(err error) bool { return errors.Is(err, resilience.ErrOpen) }

func Test1TripsAtThreshold(t *testing.T) {
	b := newBreaker()
	for range threshold - 1 {
		_ = b.Do(fail)
	}
	if rejected(b.Do(ok)) {
		t.Fatal("opened too early")
	}
	trip(b)
	if !rejected(b.Do(ok)) || b.State() != resilience.Open {
		t.Fatal("not open after threshold")
	}
}

func Test2SuccessResetsCount(t *testing.T) {
	b := newBreaker()
	for range 5 {
		_ = b.Do(fail)
		_ = b.Do(fail)
		_ = b.Do(ok)
	}
	if rejected(b.Do(ok)) {
		t.Fatal("opened although failures were never consecutive")
	}
}

func Test3OpenRejectsWithoutCalling(t *testing.T) {
	b := newBreaker()
	trip(b)
	called := false
	err := b.Do(func() error { called = true; return nil })
	if !rejected(err) || called {
		t.Fatalf("rejected=%v called=%v", rejected(err), called)
	}
}

func Test4HalfOpenLimitsConcurrentProbes(t *testing.T) {
	b := newBreaker()
	trip(b)
	time.Sleep(timeout + 10*time.Millisecond)
	if b.State() != resilience.HalfOpen {
		t.Fatalf("state = %v", b.State())
	}
	release := make(chan struct{})
	var started, rej atomic.Int32
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			err := b.Do(func() error { started.Add(1); <-release; return nil })
			if rejected(err) {
				rej.Add(1)
			}
		})
	}
	time.Sleep(30 * time.Millisecond)
	close(release)
	wg.Wait()
	if started.Load() != maxReq || rej.Load() != 5-maxReq {
		t.Fatalf("started=%d rejected=%d, want %d/%d", started.Load(), rej.Load(), maxReq, 5-maxReq)
	}
}

func Test5HalfOpenSuccessesClose(t *testing.T) {
	b := newBreaker()
	trip(b)
	time.Sleep(timeout + 10*time.Millisecond)
	for range maxReq {
		if err := b.Do(ok); err != nil {
			t.Fatal(err)
		}
	}
	for range 10 {
		if rejected(b.Do(ok)) {
			t.Fatal("not closed after successful probes")
		}
	}
	if b.State() != resilience.Closed {
		t.Fatalf("state = %v", b.State())
	}
}

func Test6HalfOpenFailureReopens(t *testing.T) {
	b := newBreaker()
	trip(b)
	time.Sleep(timeout + 10*time.Millisecond)
	_ = b.Do(fail)
	if !rejected(b.Do(ok)) {
		t.Fatal("not open again after failed probe")
	}
}

func Test7Concurrent(t *testing.T) {
	b := newBreaker()
	const g, n = 64, 2000
	var executed, rej atomic.Int64
	var wg sync.WaitGroup
	for i := range g {
		wg.Go(func() {
			for j := range n {
				err := b.Do(func() error {
					executed.Add(1)
					if (i+j)%7 == 0 {
						return errBoom
					}
					return nil
				})
				if rejected(err) {
					rej.Add(1)
				}
			}
		})
	}
	wg.Wait()
	if executed.Load()+rej.Load() != g*n {
		t.Fatalf("executed %d + rejected %d != %d", executed.Load(), rej.Load(), g*n)
	}
}

func TestIsFailure(t *testing.T) {
	errInput := errors.New("bad input")
	b := resilience.NewBreaker(resilience.BreakerSettings{
		FailureThreshold: 1,
		IsFailure:        func(err error) bool { return err != nil && !errors.Is(err, errInput) },
	})
	for range 10 {
		if err := b.Do(func() error { return errInput }); !errors.Is(err, errInput) {
			t.Fatal(err)
		}
	}
	if b.State() != resilience.Closed {
		t.Fatal("caller errors opened the breaker")
	}
}

func TestPanicCountsAsFailure(t *testing.T) {
	b := resilience.NewBreaker(resilience.BreakerSettings{FailureThreshold: 1})
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("panic swallowed")
			}
		}()
		_ = b.Do(func() error { panic("x") })
	}()
	if b.State() != resilience.Open {
		t.Fatalf("state = %v", b.State())
	}
}

func TestLateResultFromClosedStateIgnored(t *testing.T) {
	b := resilience.NewBreaker(resilience.BreakerSettings{FailureThreshold: 1, OpenTimeout: 20 * time.Millisecond, HalfOpenMax: 1})
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		_ = b.Do(func() error { <-release; return nil }) // slow call that started while closed
		close(done)
	}()
	time.Sleep(5 * time.Millisecond)
	_ = b.Do(fail) // opens
	time.Sleep(30 * time.Millisecond)
	if b.State() != resilience.HalfOpen {
		t.Fatalf("state = %v", b.State())
	}
	close(release)
	<-done
	// The late success must not count as the half-open probe.
	probe := make(chan struct{})
	go func() { _ = b.Do(func() error { <-probe; return nil }) }()
	time.Sleep(5 * time.Millisecond)
	if !rejected(b.Do(ok)) {
		t.Fatal("second probe allowed: late result changed half-open counters")
	}
	close(probe)
}

func TestStateChangeHook(t *testing.T) {
	var mu sync.Mutex
	var changes []string
	b := resilience.NewBreaker(resilience.BreakerSettings{
		FailureThreshold: 1, OpenTimeout: 10 * time.Millisecond,
		OnStateChange: func(from, to resilience.State) {
			mu.Lock()
			defer mu.Unlock()
			changes = append(changes, from.String()+">"+to.String())
		},
	})
	_ = b.Do(fail)
	time.Sleep(15 * time.Millisecond)
	_ = b.Do(ok)
	mu.Lock()
	defer mu.Unlock()
	if got := fmt.Sprint(changes); got != "[closed>open open>half-open half-open>closed]" {
		t.Fatal(got)
	}
}

func Example() {
	b := resilience.NewBreaker(resilience.BreakerSettings{
		FailureThreshold: 2,
		OpenTimeout:      30 * time.Second,
	})
	callPayments := func() error { return errors.New("payments: 503") }

	for range 3 {
		err := b.Do(callPayments)
		fmt.Println(err, b.State())
	}
	// Output:
	// payments: 503 closed
	// payments: 503 open
	// resilience: circuit breaker is open open
}
