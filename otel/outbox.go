package otel

import (
	"context"
	"time"

	otelapi "go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/AndreeJait/go-corekit/outbox"
	"github.com/AndreeJait/go-corekit/pubsub"
)

// PendingCounter is an [outbox.Store] that can count the messages waiting
// to be relayed. The outbox/postgres and outbox/mysql stores implement it.
type PendingCounter interface {
	Pending(ctx context.Context) (int64, error)
}

// OutboxStore wraps s for the relay, so it is traced and measured. Give the
// wrapped store to [outbox.NewRelay]; the business code's [outbox.Publisher]
// can keep the plain one.
//
//	store := outboxpg.New(txm)
//	relay := outbox.NewRelay(otelkit.OutboxStore(store), kafkaPublisher)
//
// Each batch that has messages gets a span named "outbox relay". It starts
// a new trace, linked to the trace of every message in the batch, because
// one batch carries messages from many requests. The consumer still
// continues the request's trace: the headers saved with each message are
// sent unchanged. Polls that find nothing record no span.
//
// Metrics:
//   - corekit.outbox.relay.duration: histogram of relay rounds that moved
//     messages or failed, with error.type on failures. Empty polls are
//     left out, so they do not hide slow rounds.
//   - corekit.outbox.relayed: counter of published messages, by
//     messaging.destination.name.
//   - corekit.outbox.pending: gauge of messages waiting, read when metrics
//     are collected, if s is a [PendingCounter]. If it keeps growing, the
//     relay is down or the broker cannot keep up.
func OutboxStore(s outbox.Store) outbox.Store {
	m := otelapi.Meter(scope)
	o := outboxStore{Store: s}
	o.duration, _ = m.Float64Histogram("corekit.outbox.relay.duration", metric.WithUnit("s"),
		metric.WithDescription("Duration of outbox relay rounds that moved messages or failed."))
	o.relayed, _ = m.Int64Counter("corekit.outbox.relayed", metric.WithUnit("{message}"),
		metric.WithDescription("Messages published by the outbox relay, by messaging.destination.name."))
	if pc, ok := s.(PendingCounter); ok {
		_, _ = m.Int64ObservableGauge("corekit.outbox.pending", metric.WithUnit("{message}"),
			metric.WithDescription("Messages saved in the outbox and not yet published."),
			metric.WithInt64Callback(func(ctx context.Context, obs metric.Int64Observer) error {
				n, err := pc.Pending(ctx)
				if err != nil {
					return err
				}
				obs.Observe(n)
				return nil
			}))
	}
	return o
}

type outboxStore struct {
	outbox.Store
	duration metric.Float64Histogram
	relayed  metric.Int64Counter
}

func (s outboxStore) Relay(ctx context.Context, limit int, publish func(ctx context.Context, msgs []pubsub.Message) error) (int, error) {
	start := time.Now()
	n, err := s.Store.Relay(ctx, limit, func(ctx context.Context, msgs []pubsub.Message) error {
		prop := otelapi.GetTextMapPropagator()
		links := make([]trace.Link, 0, len(msgs))
		for _, m := range msgs {
			if sc := trace.SpanContextFromContext(prop.Extract(context.Background(), propagation.MapCarrier(m.Headers))); sc.IsValid() {
				links = append(links, trace.Link{SpanContext: sc})
			}
		}
		ctx, span := otelapi.Tracer(scope).Start(ctx, "outbox relay",
			trace.WithNewRoot(), trace.WithLinks(links...), trace.WithSpanKind(trace.SpanKindProducer),
			trace.WithAttributes(semconv.MessagingBatchMessageCount(len(msgs))))
		err := publish(ctx, msgs)
		endSpan(span, err)
		if err == nil {
			for _, m := range msgs {
				s.relayed.Add(ctx, 1, metric.WithAttributes(semconv.MessagingDestinationName(m.Topic)))
			}
		}
		return err
	})
	if n > 0 || err != nil {
		var attrs []attribute.KeyValue
		if err != nil {
			attrs = append(attrs, errorType(err))
		}
		s.duration.Record(context.WithoutCancel(ctx), time.Since(start).Seconds(), metric.WithAttributes(attrs...))
	}
	return n, err
}
