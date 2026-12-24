package otel_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	otelapi "go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/trace"

	"github.com/AndreeJait/go-corekit/errs"
	otelkit "github.com/AndreeJait/go-corekit/otel"
	"github.com/AndreeJait/go-corekit/outbox"
	"github.com/AndreeJait/go-corekit/pubsub"
	"github.com/AndreeJait/go-corekit/pubsub/memory"
	"github.com/AndreeJait/go-corekit/scheduler"
	schedmem "github.com/AndreeJait/go-corekit/scheduler/memory"
)

// points returns the data points of the named metric as label maps with
// the point's count (histograms) or value (sums, gauges).
func points(t *testing.T, reader *sdkmetric.ManualReader, name string) []map[string]any {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	add := func(set attribute.Set, v any) {
		m := map[string]any{"value": v}
		for _, kv := range set.ToSlice() {
			m[string(kv.Key)] = kv.Value.AsInterface()
		}
		out = append(out, m)
	}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != name {
				continue
			}
			switch d := m.Data.(type) {
			case metricdata.Histogram[float64]:
				for _, p := range d.DataPoints {
					add(p.Attributes, p.Count)
				}
			case metricdata.Sum[int64]:
				for _, p := range d.DataPoints {
					add(p.Attributes, p.Value)
				}
			case metricdata.Gauge[int64]:
				for _, p := range d.DataPoints {
					add(p.Attributes, p.Value)
				}
			}
		}
	}
	return out
}

// find returns the point whose labels include want.
func find(t *testing.T, pts []map[string]any, want map[string]any) map[string]any {
	t.Helper()
next:
	for _, p := range pts {
		for k, v := range want {
			if p[k] != v {
				continue next
			}
		}
		return p
	}
	t.Fatalf("no point with %v in %v", want, pts)
	return nil
}

func TestChildSpansOnly(t *testing.T) {
	spans, _ := setup(t)
	tracer := otelkit.ChildSpansOnly(otelapi.GetTracerProvider()).Tracer("client")

	ctx, span := tracer.Start(context.Background(), "XREADGROUP")
	span.End()
	if span.IsRecording() || trace.SpanFromContext(ctx).SpanContext().IsValid() {
		t.Fatal("a span without a parent was recorded")
	}

	parentCtx, parent := otelapi.Tracer("app").Start(context.Background(), "job")
	_, child := tracer.Start(parentCtx, "SET")
	child.End()
	parent.End()

	got := spans.GetSpans()
	if len(got) != 2 {
		t.Fatalf("got %d spans, want job and SET", len(got))
	}
	if set := byName(t, got, "SET"); set.Parent.SpanID() != parent.SpanContext().SpanID() {
		t.Fatal("SET is not a child of job")
	}
}

func TestJob(t *testing.T) {
	spans, reader := setup(t)
	errBoom := errors.New("boom")
	run := func(name string, fn func(context.Context) error) {
		t.Helper()
		j := otelkit.Job(scheduler.Job{Name: name, Schedule: scheduler.Every(time.Hour), Run: fn})
		func() {
			defer func() { _ = recover() }()
			_ = j.Run(context.Background())
		}()
	}
	run("ok-job", func(ctx context.Context) error {
		_, s := otelapi.Tracer("t").Start(ctx, "SELECT")
		s.End()
		return nil
	})
	run("failing-job", func(context.Context) error { return errBoom })
	run("panicking-job", func(context.Context) error { panic("bad") })

	got := spans.GetSpans()
	job := byName(t, got, "job ok-job")
	if byName(t, got, "SELECT").Parent.SpanID() != job.SpanContext.SpanID() {
		t.Error("the job's SELECT is not a child of the job span")
	}
	for _, name := range []string{"job failing-job", "job panicking-job"} {
		if s := byName(t, got, name); s.Status.Code.String() != "Error" {
			t.Errorf("%s status = %v, want Error", name, s.Status.Code)
		}
	}
	pts := points(t, reader, "corekit.job.duration")
	find(t, pts, map[string]any{"job.name": "ok-job", "outcome": "ok"})
	find(t, pts, map[string]any{"job.name": "failing-job", "outcome": "error"})
	find(t, pts, map[string]any{"job.name": "panicking-job", "outcome": "error"})
	if len(pts) != 3 {
		t.Errorf("got %d series, want 3: %v", len(pts), pts)
	}
}

func TestJobPanicReachesScheduler(t *testing.T) {
	setup(t)
	j := otelkit.Job(scheduler.Job{Name: "p", Schedule: scheduler.Every(time.Hour), Run: func(context.Context) error { panic("bad") }})
	defer func() {
		if r := recover(); r != "bad" {
			t.Fatalf("recover() = %v, want the job's panic", r)
		}
	}()
	_ = j.Run(context.Background())
}

// TestLockerSkipped runs two schedulers sharing one locker, so each tick
// runs once and is skipped once. It also pins the lock key format that
// Locker reads the job name from.
func TestLockerSkipped(t *testing.T) {
	_, reader := setup(t)
	locker := otelkit.Locker(schedmem.NewLocker())
	var mu sync.Mutex
	runs := 0
	job := otelkit.Job(scheduler.Job{Name: "sync-stock", Schedule: scheduler.Every(20 * time.Millisecond), Run: func(context.Context) error {
		mu.Lock()
		runs++
		mu.Unlock()
		return nil
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 110*time.Millisecond)
	defer cancel()
	var wg sync.WaitGroup
	for range 2 {
		s := schedmem.NewScheduler(schedmem.WithLocker(locker))
		if err := s.Add(job); err != nil {
			t.Fatal(err)
		}
		wg.Go(func() { _ = s.Run(ctx) })
	}
	wg.Wait()

	pts := points(t, reader, "corekit.job.duration")
	ok := find(t, pts, map[string]any{"job.name": "sync-stock", "outcome": "ok"})
	skipped := find(t, pts, map[string]any{"job.name": "sync-stock", "outcome": "skipped"})
	mu.Lock()
	defer mu.Unlock()
	if ok["value"] != uint64(runs) || skipped["value"].(uint64) == 0 {
		t.Fatalf("ok = %v, skipped = %v, runs = %d; want one ok per run and skipped ticks", ok["value"], skipped["value"], runs)
	}
}

// fakeStore is an in-memory outbox.Store and PendingCounter.
type fakeStore struct {
	mu   sync.Mutex
	msgs []pubsub.Message
}

func (s *fakeStore) Add(_ context.Context, msgs ...pubsub.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.msgs = append(s.msgs, msgs...)
	return nil
}

func (s *fakeStore) Relay(ctx context.Context, limit int, publish func(context.Context, []pubsub.Message) error) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	batch := s.msgs[:min(limit, len(s.msgs))]
	if len(batch) == 0 {
		return 0, nil
	}
	if err := publish(ctx, batch); err != nil {
		return 0, err
	}
	s.msgs = s.msgs[len(batch):]
	return len(batch), nil
}

func (s *fakeStore) Pending(context.Context) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return int64(len(s.msgs)), nil
}

type pubFunc func(ctx context.Context, msgs ...pubsub.Message) error

func (f pubFunc) Publish(ctx context.Context, msgs ...pubsub.Message) error { return f(ctx, msgs...) }

func TestOutboxStore(t *testing.T) {
	spans, reader := setup(t)
	store := &fakeStore{}
	relayStore := otelkit.OutboxStore(store) // registers the pending gauge
	// Business code saves through the traced outbox publisher, in a request.
	reqCtx, req := otelapi.Tracer("t").Start(context.Background(), "POST /orders")
	pub := otelkit.Publisher(outbox.NewPublisher(store))
	if err := pub.Publish(reqCtx, pubsub.Message{Topic: "orders.created"}, pubsub.Message{Topic: "orders.paid"}); err != nil {
		t.Fatal(err)
	}
	req.End()
	if pts := points(t, reader, "corekit.outbox.pending"); len(pts) != 0 {
		t.Fatalf("pending = %v before the relay ever counted, want no point", pts)
	}

	var sent []pubsub.Message
	fail := true
	broker := pubFunc(func(_ context.Context, msgs ...pubsub.Message) error {
		if fail {
			return errs.New(errs.Unavailable, "broker down")
		}
		sent = append(sent, msgs...)
		return nil
	})
	relay := outbox.NewRelay(relayStore, broker)
	ctx := context.Background()
	if _, err := relay.RelayOnce(ctx); err == nil {
		t.Fatal("want the broker error")
	}
	if p := find(t, points(t, reader, "corekit.outbox.pending"), nil); p["value"] != int64(2) {
		t.Fatalf("pending = %v after the failed round, want 2", p["value"])
	}
	fail = false
	if n, err := relay.RelayOnce(ctx); n != 2 || err != nil {
		t.Fatalf("RelayOnce = %d, %v", n, err)
	}
	if n, _ := relay.RelayOnce(ctx); n != 0 { // empty poll: no span, no duration point
		t.Fatalf("empty poll relayed %d", n)
	}

	var relaySpans int
	for _, s := range spans.GetSpans() {
		if s.Name != "outbox relay" {
			continue
		}
		relaySpans++
		if s.Parent.IsValid() || len(s.Links) != 2 || s.Links[0].SpanContext.TraceID() != req.SpanContext().TraceID() {
			t.Errorf("relay span: parent %v, %d links; want a new trace linked to the request twice", s.Parent.IsValid(), len(s.Links))
		}
	}
	if relaySpans != 2 {
		t.Errorf("got %d relay spans, want 2 (failed + ok; the empty poll records none)", relaySpans)
	}
	if got := trace.SpanContextFromContext(otelapi.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier(sent[0].Headers))); got.TraceID() != req.SpanContext().TraceID() {
		t.Error("the relayed message lost the request's trace context")
	}

	dur := points(t, reader, "corekit.outbox.relay.duration")
	find(t, dur, map[string]any{"error.type": "unavailable"})
	if len(dur) != 2 || find(t, dur, map[string]any{"error.type": nil})["value"] != uint64(1) {
		t.Errorf("duration points = %v, want one failed and one ok round", dur)
	}
	relayed := points(t, reader, "corekit.outbox.relayed")
	find(t, relayed, map[string]any{"messaging.destination.name": "orders.created", "value": int64(1)})
	find(t, relayed, map[string]any{"messaging.destination.name": "orders.paid", "value": int64(1)})
	if p := find(t, points(t, reader, "corekit.outbox.pending"), nil); p["value"] != int64(0) {
		t.Fatalf("pending = %v after relay, want 0", p["value"])
	}
	// Collecting must not query the store: at shutdown its pool is closed.
	store.mu.Lock()
	defer store.mu.Unlock()
	if p := find(t, points(t, reader, "corekit.outbox.pending"), nil); p["value"] != int64(0) {
		t.Fatalf("pending = %v while the store is locked, want the cached 0", p["value"])
	}
}

func TestMessagingMetrics(t *testing.T) {
	_, reader := setup(t)
	broker := memory.New(memory.WithRedeliveryDelay(time.Hour))
	pub := otelkit.Publisher(broker)
	done := make(chan struct{}, 2)
	h := pubsub.Chain(func(_ context.Context, m pubsub.Message) error {
		defer func() { done <- struct{}{} }()
		if string(m.Payload) == "bad" {
			return errs.New(errs.Invalid, "bad payload")
		}
		return nil
	}, otelkit.Consume())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = broker.Subscribe(ctx, "orders.created", h) }()
	time.Sleep(20 * time.Millisecond)
	for _, p := range []string{"ok", "bad"} {
		if err := pub.Publish(ctx, pubsub.Message{Topic: "orders.created", Payload: []byte(p)}); err != nil {
			t.Fatal(err)
		}
	}
	<-done
	<-done

	send := points(t, reader, "messaging.client.operation.duration")
	find(t, send, map[string]any{"messaging.destination.name": "orders.created", "messaging.operation.name": "send", "value": uint64(2)})
	proc := points(t, reader, "messaging.process.duration")
	find(t, proc, map[string]any{"messaging.operation.name": "process", "error.type": nil, "value": uint64(1)})
	find(t, proc, map[string]any{"messaging.operation.name": "process", "error.type": "invalid", "value": uint64(1)})
}
