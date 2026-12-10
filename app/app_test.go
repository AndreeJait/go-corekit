package app_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/app"
)

func quiet() app.Option { return app.WithLogger(slog.New(slog.DiscardHandler)) }

// worker runs until ctx is canceled and records that it stopped.
func worker(stopped *sync.WaitGroup) app.Component {
	stopped.Add(1)
	return app.ComponentFunc(func(ctx context.Context) error {
		defer stopped.Done()
		<-ctx.Done()
		return nil
	})
}

func TestFailingComponentStopsOthers(t *testing.T) {
	var stopped sync.WaitGroup
	boom := errors.New("boom")
	a := app.New(quiet(), app.WithSignals())
	a.Add("w1", worker(&stopped))
	a.Add("w2", worker(&stopped))
	a.Add("bad", app.ComponentFunc(func(context.Context) error { return boom }))

	err := a.Run(context.Background())
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "bad") {
		t.Fatalf("err = %v, want boom with component name", err)
	}
	stopped.Wait() // returns only if both workers stopped
}

func TestContextCancelIsCleanStop(t *testing.T) {
	var stopped sync.WaitGroup
	a := app.New(quiet(), app.WithSignals())
	a.Add("w", worker(&stopped))
	a.Add("returns-ctx-err", app.ComponentFunc(func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}))
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(10*time.Millisecond, cancel)
	if err := a.Run(ctx); err != nil {
		t.Fatal(err)
	}
	stopped.Wait()
}

func TestStopTimeout(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	a := app.New(quiet(), app.WithSignals(), app.WithStopTimeout(20*time.Millisecond))
	a.Add("stuck", app.ComponentFunc(func(context.Context) error { <-release; return nil }))
	a.Add("quits", app.ComponentFunc(func(context.Context) error { return nil }))

	err := a.Run(context.Background())
	if !errors.Is(err, app.ErrStopTimeout) || !strings.Contains(err.Error(), "stuck") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "quits") {
		t.Fatalf("stopped component listed as still running: %v", err)
	}
}

func TestStopHooksRunInReverseAfterComponents(t *testing.T) {
	var mu sync.Mutex
	var order []string
	add := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }

	a := app.New(quiet(), app.WithSignals())
	a.Add("server", app.ComponentFunc(func(ctx context.Context) error {
		<-ctx.Done()
		add("server stopped")
		return nil
	}))
	a.OnStop("db", func(context.Context) error { add("db closed"); return nil })
	a.OnStop("cache", func(context.Context) error { add("cache closed"); return errors.New("flush failed") })

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := a.Run(ctx)
	if err == nil || !strings.Contains(err.Error(), "stop hook cache: flush failed") {
		t.Fatalf("err = %v", err)
	}
	want := []string{"server stopped", "cache closed", "db closed"}
	if !slices.Equal(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
}

func TestStopHookTimeout(t *testing.T) {
	a := app.New(quiet(), app.WithSignals(), app.WithStopTimeout(20*time.Millisecond))
	a.OnStop("slow", func(ctx context.Context) error { <-ctx.Done(); time.Sleep(50 * time.Millisecond); return nil })
	err := a.Run(context.Background())
	if !errors.Is(err, app.ErrStopTimeout) || !strings.Contains(err.Error(), "slow") {
		t.Fatalf("err = %v", err)
	}
}

func TestPanicBecomesError(t *testing.T) {
	a := app.New(quiet(), app.WithSignals())
	a.Add("p", app.ComponentFunc(func(context.Context) error { panic("oops") }))
	a.OnStop("h", func(context.Context) error { panic("hook oops") })
	err := a.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "p: panic: oops") || !strings.Contains(err.Error(), "hook oops") {
		t.Fatalf("err = %v", err)
	}
}

func TestShutdownContext(t *testing.T) {
	var got time.Duration
	a := app.New(quiet(), app.WithSignals(), app.WithStopTimeout(3*time.Second))
	a.Add("c", app.ComponentFunc(func(ctx context.Context) error {
		sctx, cancel := app.ShutdownContext(ctx)
		defer cancel()
		dl, _ := sctx.Deadline()
		got = time.Until(dl)
		if sctx.Err() != nil {
			return errors.New("shutdown context already done")
		}
		return nil
	}))
	if err := a.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got <= 2*time.Second || got > 3*time.Second {
		t.Fatalf("deadline in %v, want about 3s", got)
	}

	sctx, cancel := app.ShutdownContext(context.Background())
	defer cancel()
	dl, _ := sctx.Deadline()
	if d := time.Until(dl); d <= app.DefaultStopTimeout-time.Second {
		t.Fatalf("default deadline in %v", d)
	}
}

func Example() {
	a := app.New(app.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))

	a.Add("worker", app.ComponentFunc(func(ctx context.Context) error {
		fmt.Println("worker running")
		<-ctx.Done() // SIGTERM, SIGINT, or another component exited
		fmt.Println("worker stopped")
		return nil
	}))
	a.OnStop("database", func(context.Context) error {
		fmt.Println("database closed")
		return nil
	})

	// Stop after a moment; in a real service SIGTERM does this.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	fmt.Println("run:", a.Run(ctx))
	// Output:
	// worker running
	// worker stopped
	// database closed
	// run: <nil>
}
