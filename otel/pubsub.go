package otel

import (
	"context"
	"maps"
	"time"

	otelapi "go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/pubsub"
)

const scope = "github.com/AndreeJait/go-corekit/otel"

// Publisher wraps p so each message gets a producer span and carries the
// trace context in its Headers (W3C traceparent), for [Consume] on the
// other side. The caller's Headers map is not modified.
//
// Wrap the outbox publisher the same way: headers are stored with the
// event, so the trace continues after the relay sends it.
//
// Each message also records messaging.client.operation.duration (the
// time of the Publish call), with messaging.destination.name,
// messaging.operation.name "send" and, on failure, error.type.
func Publisher(p pubsub.Publisher) pubsub.Publisher {
	h, _ := otelapi.Meter(scope).Float64Histogram("messaging.client.operation.duration", metric.WithUnit("s"),
		metric.WithDescription("Duration of messaging operations, per message."))
	return publisher{next: p, hist: h}
}

type publisher struct {
	next pubsub.Publisher
	hist metric.Float64Histogram
}

func (p publisher) Publish(ctx context.Context, msgs ...pubsub.Message) error {
	tracer := otelapi.Tracer(scope)
	prop := otelapi.GetTextMapPropagator()
	spans := make([]trace.Span, len(msgs))
	out := make([]pubsub.Message, len(msgs))
	for i, m := range msgs {
		sctx, span := tracer.Start(ctx, "send "+m.Topic,
			trace.WithSpanKind(trace.SpanKindProducer),
			trace.WithAttributes(messageAttrs(m, "send")...))
		h := make(map[string]string, len(m.Headers)+2)
		maps.Copy(h, m.Headers)
		prop.Inject(sctx, propagation.MapCarrier(h))
		m.Headers = h
		out[i], spans[i] = m, span
	}
	start := time.Now()
	err := p.next.Publish(ctx, out...)
	d := time.Since(start).Seconds()
	for i, span := range spans {
		endSpan(span, err)
		p.hist.Record(context.WithoutCancel(ctx), d, metric.WithAttributes(metricAttrs(msgs[i].Topic, "send", err)...))
	}
	return err
}

// Consume is a subscriber middleware that continues the trace from the
// message headers (set by [Publisher]) with a consumer span around the
// handler. A handler error marks the span as failed. Put it first:
//
//	h := pubsub.Chain(handle, otelkit.Consume(), middleware.Recover(), middleware.Log(log), ...)
//
// Each message also records messaging.process.duration, with
// messaging.destination.name, messaging.operation.name "process" and, when
// the handler fails, error.type (the errs kind, such as "internal").
// Since middleware.Recover runs inside it, a panic counts as an error.
func Consume() pubsub.Middleware {
	hist, _ := otelapi.Meter(scope).Float64Histogram("messaging.process.duration", metric.WithUnit("s"),
		metric.WithDescription("Duration of message handlers."))
	return func(next pubsub.Handler) pubsub.Handler {
		return func(ctx context.Context, msg pubsub.Message) error {
			start := time.Now()
			ctx = otelapi.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier(msg.Headers))
			ctx, span := otelapi.Tracer(scope).Start(ctx, "process "+msg.Topic,
				trace.WithSpanKind(trace.SpanKindConsumer),
				trace.WithAttributes(messageAttrs(msg, "process")...))
			err := next(ctx, msg)
			endSpan(span, err)
			hist.Record(context.WithoutCancel(ctx), time.Since(start).Seconds(),
				metric.WithAttributes(metricAttrs(msg.Topic, "process", err)...))
			return err
		}
	}
}

// metricAttrs are the low-cardinality labels of the messaging metrics.
func metricAttrs(topic, op string, err error) []attribute.KeyValue {
	attrs := []attribute.KeyValue{semconv.MessagingDestinationName(topic), semconv.MessagingOperationName(op)}
	if err != nil {
		attrs = append(attrs, errorType(err))
	}
	return attrs
}

// errorType is the error.type label: the errs kind of err ("internal",
// "not_found", ...), never the message, so it has a handful of values.
func errorType(err error) attribute.KeyValue {
	return semconv.ErrorTypeKey.String(errs.KindOf(err).String())
}

// endSpan marks span failed when err is not nil, then ends it.
func endSpan(span trace.Span, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		span.SetAttributes(errorType(err))
	}
	span.End()
}

func messageAttrs(m pubsub.Message, op string) []attribute.KeyValue {
	attrs := []attribute.KeyValue{
		semconv.MessagingDestinationName(m.Topic),
		semconv.MessagingOperationName(op),
		semconv.MessagingMessageBodySize(len(m.Payload)),
	}
	if m.ID != "" {
		attrs = append(attrs, semconv.MessagingMessageID(m.ID))
	}
	return attrs
}
