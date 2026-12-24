package otel

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	otelapi "go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/AndreeJait/go-corekit/scheduler"
)

// Job outcomes, the values of the outcome label of corekit.job.duration.
const (
	OutcomeOK      = "ok"      // Run returned nil
	OutcomeError   = "error"   // Run returned an error or panicked
	OutcomeSkipped = "skipped" // another instance held the tick's lock; see [Locker]
)

var jobNameKey = attribute.Key("job.name")

// jobDuration returns the corekit.job.duration histogram. Instruments from
// the global meter follow a provider set later by [Setup].
func jobDuration() metric.Float64Histogram {
	h, _ := otelapi.Meter(scope).Float64Histogram("corekit.job.duration",
		metric.WithUnit("s"),
		metric.WithDescription("Duration of scheduler job runs, by job.name and outcome (ok, error, skipped)."))
	return h
}

// Job wraps j so each run gets a span named "job <name>" and records
// corekit.job.duration with the job.name and outcome labels. A run that
// returns an error or panics marks the span failed and has outcome error;
// the panic is passed on to the scheduler, which logs it.
//
//	sched.Add(otelkit.Job(scheduler.Job{Name: "expire-orders", Schedule: scheduler.Every(time.Minute), Run: expire}))
//
// Redis, SQL and HTTP calls made by the job are children of its span. Wrap
// the scheduler's locker with [Locker] to count skipped ticks too.
func Job(j scheduler.Job) scheduler.Job {
	run, name := j.Run, j.Name
	if run == nil {
		return j // Validate reports it
	}
	hist := jobDuration()
	attrs := attribute.NewSet(jobNameKey.String(name))
	j.Run = func(ctx context.Context) (err error) {
		start := time.Now()
		ctx, span := otelapi.Tracer(scope).Start(ctx, "job "+name, trace.WithAttributes(jobNameKey.String(name)))
		defer func() {
			r := recover()
			if r != nil {
				err = fmt.Errorf("panic: %v", r)
			}
			outcome := OutcomeOK
			if err != nil {
				outcome = OutcomeError
			}
			endSpan(span, err)
			hist.Record(context.WithoutCancel(ctx), time.Since(start).Seconds(),
				metric.WithAttributeSet(attrs), metric.WithAttributes(attribute.String("outcome", outcome)))
			if r != nil {
				panic(r)
			}
		}()
		return run(ctx)
	}
	return j
}

// Locker wraps l so a tick skipped because another instance holds its lock
// records corekit.job.duration with outcome skipped (the time spent asking
// for the lock). Use it with [Job]:
//
//	sched := memory.NewScheduler(memory.WithLocker(otelkit.Locker(schedredis.New(rdb))))
//
// It reads the job name from the lock key the scheduler/memory scheduler
// builds ("scheduler:<job>:<tick>"); other keys are counted as job
// "unknown".
func Locker(l scheduler.Locker) scheduler.Locker { return locker{next: l, hist: jobDuration()} }

type locker struct {
	next scheduler.Locker
	hist metric.Float64Histogram
}

func (l locker) Lock(ctx context.Context, key string, ttl time.Duration) (scheduler.Lock, error) {
	start := time.Now()
	lock, err := l.next.Lock(ctx, key, ttl)
	if errors.Is(err, scheduler.ErrLocked) {
		l.hist.Record(context.WithoutCancel(ctx), time.Since(start).Seconds(),
			metric.WithAttributes(jobNameKey.String(jobFromKey(key)), attribute.String("outcome", OutcomeSkipped)))
	}
	return lock, err
}

// jobFromKey returns <job> from "scheduler:<job>:<tick>". The tick is never
// returned: it would make one series per tick.
func jobFromKey(key string) string {
	rest, ok := strings.CutPrefix(key, "scheduler:")
	if i := strings.LastIndexByte(rest, ':'); ok && i > 0 {
		return rest[:i]
	}
	return "unknown"
}
