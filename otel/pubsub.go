package otel

import (
	"context"
	"maps"

	otelapi "go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/AndreeJait/go-corekit/pubsub"
)

const scope = "github.com/AndreeJait/go-corekit/otel"

// Publisher wraps p so each message gets a producer span and carries the
// trace context in its Headers (W3C traceparent), for [Consume] on the
// other side. The caller's Headers map is not modified.
//
// Wrap the outbox publisher the same way: headers are stored with the
// event, so the trace continues after the relay sends it.
func Publisher(p pubsub.Publisher) pubsub.Publisher { return publisher{p} }

type publisher struct{ next pubsub.Publisher }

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
	err := p.next.Publish(ctx, out...)
	for _, span := range spans {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}
	return err
}

// Consume is a subscriber middleware that continues the trace from the
// message headers (set by [Publisher]) with a consumer span around the
// handler. A handler error marks the span as failed. Put it first:
//
//	h := pubsub.Chain(handle, otelkit.Consume(), middleware.Recover(), middleware.Log(log), ...)
func Consume() pubsub.Middleware {
	return func(next pubsub.Handler) pubsub.Handler {
		return func(ctx context.Context, msg pubsub.Message) error {
			ctx = otelapi.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier(msg.Headers))
			ctx, span := otelapi.Tracer(scope).Start(ctx, "process "+msg.Topic,
				trace.WithSpanKind(trace.SpanKindConsumer),
				trace.WithAttributes(messageAttrs(msg, "process")...))
			defer span.End()
			err := next(ctx, msg)
			if err != nil {
				span.RecordError(err)
				span.SetStatus(codes.Error, err.Error())
			}
			return err
		}
	}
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
