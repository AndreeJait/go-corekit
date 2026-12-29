package clock_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/clock"
)

var start = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func fired(t clock.Timer) bool {
	select {
	case <-t.C():
		return true
	default:
		return false
	}
}

func TestFake(t *testing.T) {
	c := clock.NewFake(start)
	a, b, stopped := c.NewTimer(time.Second), c.NewTimer(3*time.Second), c.NewTimer(time.Second)
	if !stopped.Stop() || stopped.Stop() {
		t.Fatal("Stop must be true once")
	}
	if now := c.NewTimer(0); !fired(now) {
		t.Fatal("timer of 0 did not fire")
	}
	c.Advance(999 * time.Millisecond)
	if fired(a) {
		t.Fatal("fired early")
	}
	c.Advance(time.Millisecond)
	if !fired(a) || fired(b) || fired(stopped) || a.Stop() {
		t.Fatal("after 1 s only a must have fired")
	}
	c.Advance(time.Hour)
	if at := <-b.C(); !at.Equal(start.Add(3 * time.Second)) {
		t.Fatalf("b fired at %v", at)
	}
	if got := c.Now(); !got.Equal(start.Add(time.Hour + time.Second)) {
		t.Fatalf("Now = %v", got)
	}
}

func TestWaitForTimers(t *testing.T) {
	c := clock.NewFake(start)
	go c.NewTimer(time.Second)
	if err := c.WaitForTimers(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if err := c.WaitForTimers(ctx, 2); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestReal(t *testing.T) {
	c := clock.Real()
	before := c.Now()
	<-c.NewTimer(5 * time.Millisecond).C()
	if d := c.Now().Sub(before); d < 5*time.Millisecond {
		t.Fatalf("waited %v", d)
	}
}
