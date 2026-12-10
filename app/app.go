// Package app runs the long-lived parts of a service (HTTP server, gRPC
// server, consumers, scheduler) together and stops them cleanly.
//
// Each part is a [Component]: it runs until its context is canceled, then
// returns. [App.Run] stops all components when the process gets SIGINT or
// SIGTERM, or as soon as one component returns. After the components stop,
// the stop hooks run in reverse order (close the database pool last).
//
//	a := app.New(app.WithStopTimeout(15 * time.Second))
//	a.Add("http", httpServer)
//	a.Add("worker", app.ComponentFunc(worker.Run))
//	a.OnStop("postgres", func(context.Context) error { pool.Close(); return nil })
//	if err := a.Run(context.Background()); err != nil { ... }
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"
)

// DefaultStopTimeout is the stop timeout used when none is set.
const DefaultStopTimeout = 15 * time.Second

// ErrStopTimeout is returned by [App.Run] when components or stop hooks did
// not finish within the stop timeout.
var ErrStopTimeout = errors.New("app: stop timeout")

// Component is a long-running part of the service.
//
// Run blocks until ctx is canceled or the component fails. On cancel it must
// stop gracefully and return nil (returning ctx.Err() is fine too). For a
// graceful shutdown that needs its own deadline, use [ShutdownContext].
type Component interface {
	Run(ctx context.Context) error
}

// ComponentFunc lets a plain function be a [Component].
type ComponentFunc func(ctx context.Context) error

// Run calls f(ctx).
func (f ComponentFunc) Run(ctx context.Context) error { return f(ctx) }

// Option configures an [App].
type Option func(*App)

// WithStopTimeout sets how long components and stop hooks get to finish
// after the stop starts. Default [DefaultStopTimeout].
func WithStopTimeout(d time.Duration) Option { return func(a *App) { a.stopTimeout = d } }

// WithLogger sets the logger for start and stop messages. Default slog.Default().
func WithLogger(l *slog.Logger) Option { return func(a *App) { a.log = l } }

// WithSignals sets the signals that start a stop. Default SIGINT and SIGTERM.
// With no signals, only the context or a component exit stops the app.
func WithSignals(sigs ...os.Signal) Option { return func(a *App) { a.signals = sigs } }

// App runs components. Create it with [New].
type App struct {
	stopTimeout time.Duration
	log         *slog.Logger
	signals     []os.Signal

	components []named[Component]
	hooks      []named[func(context.Context) error]
}

type named[T any] struct {
	name string
	v    T
}

// New returns an App.
func New(opts ...Option) *App {
	a := &App{
		stopTimeout: DefaultStopTimeout,
		log:         slog.Default(),
		signals:     []os.Signal{os.Interrupt, syscall.SIGTERM},
	}
	for _, o := range opts {
		o(a)
	}
	return a
}

// Add registers a component. Call it before [App.Run].
func (a *App) Add(name string, c Component) {
	a.components = append(a.components, named[Component]{name, c})
}

// OnStop registers a hook that runs after all components have stopped.
// Hooks run one by one in reverse order of registration. Call it before
// [App.Run].
func (a *App) OnStop(name string, fn func(ctx context.Context) error) {
	a.hooks = append(a.hooks, named[func(context.Context) error]{name, fn})
}

// Run starts all components and blocks until they have stopped and the stop
// hooks have run.
//
// The stop starts when ctx is canceled, a signal arrives, or any component
// returns. Run returns nil after a clean stop caused by a signal or ctx, and
// otherwise the errors of the components and hooks joined together.
// If components or hooks are still running after the stop timeout, the error
// includes [ErrStopTimeout] and their names.
func (a *App) Run(ctx context.Context) error {
	sigCtx, stopSignals := ctx, func() {}
	if len(a.signals) > 0 {
		sigCtx, stopSignals = signal.NotifyContext(ctx, a.signals...)
	}
	defer stopSignals()

	runCtx, cancel := context.WithCancel(withStopTimeout(sigCtx, a.stopTimeout))
	defer cancel()

	type result struct {
		i   int
		err error
	}
	results := make(chan result, len(a.components))
	for i, c := range a.components {
		go func() {
			a.log.InfoContext(ctx, "component starting", "component", c.name)
			results <- result{i, runSafe(runCtx, c.v)}
		}()
	}

	var errs []error
	stopped := make([]bool, len(a.components))
	running := len(a.components)
	if running > 0 {
		select {
		case r := <-results:
			running--
			stopped[r.i] = true
			name := a.components[r.i].name
			errs = a.collect(ctx, errs, name, r.err)
			a.log.InfoContext(ctx, "stopping: component exited", "component", name)
		case <-runCtx.Done():
			a.log.InfoContext(ctx, "stopping", "reason", context.Cause(sigCtx))
		}
	}
	stopSignals() // a second signal now kills the process the default way
	cancel()

	deadline := time.NewTimer(a.stopTimeout)
	defer deadline.Stop()
	for running > 0 {
		select {
		case r := <-results:
			running--
			stopped[r.i] = true
			errs = a.collect(ctx, errs, a.components[r.i].name, r.err)
		case <-deadline.C:
			var left []string
			for i, c := range a.components {
				if !stopped[i] {
					left = append(left, c.name)
				}
			}
			errs = append(errs, fmt.Errorf("%w: still running: %s", ErrStopTimeout, strings.Join(left, ", ")))
			running = 0
		}
	}

	errs = append(errs, a.runHooks(ctx)...)
	return errors.Join(errs...)
}

func (a *App) collect(ctx context.Context, errs []error, name string, err error) []error {
	if err == nil || errors.Is(err, context.Canceled) {
		a.log.InfoContext(ctx, "component stopped", "component", name)
		return errs
	}
	a.log.ErrorContext(ctx, "component failed", "component", name, "err", err)
	return append(errs, fmt.Errorf("%s: %w", name, err))
}

func (a *App) runHooks(ctx context.Context) []error {
	hctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), a.stopTimeout)
	defer cancel()
	var errs []error
	for _, h := range slices.Backward(a.hooks) {
		done := make(chan error, 1)
		go func() { done <- callSafe(hctx, h.v) }()
		select {
		case err := <-done:
			if err != nil {
				a.log.ErrorContext(ctx, "stop hook failed", "hook", h.name, "err", err)
				errs = append(errs, fmt.Errorf("stop hook %s: %w", h.name, err))
			}
		case <-hctx.Done():
			return append(errs, fmt.Errorf("%w: stop hook %s", ErrStopTimeout, h.name))
		}
	}
	return errs
}

func runSafe(ctx context.Context, c Component) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return c.Run(ctx)
}

func callSafe(ctx context.Context, fn func(context.Context) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return fn(ctx)
}

type stopTimeoutKey struct{}

func withStopTimeout(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, stopTimeoutKey{}, d)
}

// ShutdownContext returns a context for a graceful shutdown inside a
// component's Run, after ctx (the Run context) is canceled. It keeps ctx's
// values, is not canceled with ctx, and expires after the app's stop timeout
// (or [DefaultStopTimeout] outside an App).
//
//	<-ctx.Done()
//	sctx, cancel := app.ShutdownContext(ctx)
//	defer cancel()
//	return srv.Shutdown(sctx)
func ShutdownContext(ctx context.Context) (context.Context, context.CancelFunc) {
	d, ok := ctx.Value(stopTimeoutKey{}).(time.Duration)
	if !ok {
		d = DefaultStopTimeout
	}
	return context.WithTimeout(context.WithoutCancel(ctx), d)
}
