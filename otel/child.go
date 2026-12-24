package otel

import (
	"context"

	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/embedded"
)

// ChildSpansOnly wraps tp so its tracers start a span only when the context
// already holds a recording span. Without one, Start returns the context
// unchanged and a span that records nothing.
//
// Give it to client instrumentation that would otherwise start a trace for
// every background call: a Redis stream subscriber blocks on XREADGROUP
// every second, and a scheduler takes a Redis lock on every tick. With
// ChildSpansOnly those calls appear inside the request, message or job span
// that made them, and polls nobody asked about leave no trace:
//
//	tp := otelkit.ChildSpansOnly(otel.GetTracerProvider())
//	err := redisotel.InstrumentTracing(rdb, redisotel.WithTracerProvider(tp))
//
// otelpgx already behaves this way.
func ChildSpansOnly(tp trace.TracerProvider) trace.TracerProvider { return childProvider{tp: tp} }

type childProvider struct {
	embedded.TracerProvider
	tp trace.TracerProvider
}

func (p childProvider) Tracer(name string, opts ...trace.TracerOption) trace.Tracer {
	return childTracer{t: p.tp.Tracer(name, opts...)}
}

type childTracer struct {
	embedded.Tracer
	t trace.Tracer
}

func (t childTracer) Start(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	if parent := trace.SpanFromContext(ctx); !parent.IsRecording() {
		return ctx, parent
	}
	return t.t.Start(ctx, name, opts...)
}
