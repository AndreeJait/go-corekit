package mongo

import (
	"context"
	"errors"
	"strconv"
	"sync"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	xdriver "go.mongodb.org/mongo-driver/v2/x/mongo/driver"
	otelapi "go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
	"go.opentelemetry.io/otel/trace"
)

// OpenOption configures [Open].
type OpenOption func(*options.ClientOptions)

// WithMonitor sets the command monitor of the client, for example
// [TracingMonitor].
func WithMonitor(m *event.CommandMonitor) OpenOption {
	return func(o *options.ClientOptions) { o.SetMonitor(m) }
}

// WithTracing traces every command with [TracingMonitor]:
//
//	client, err := mongo.Open(ctx, cfg.Mongo, mongo.WithTracing())
func WithTracing() OpenOption { return WithMonitor(TracingMonitor()) }

const traceScope = "github.com/AndreeJait/go-corekit/mongo"

// TracingMonitor returns a command monitor that gives each command a client
// span through the global OpenTelemetry tracer provider, named after the
// command and collection ("find orders"), as the OpenTelemetry database
// conventions name them. The OpenTelemetry contrib otelmongo package only
// supports the v1 driver.
//
// A span starts only when the command's context already holds a recording
// span (a request, message or job), so driver background work and polls
// leave no trace. The command text is not recorded: it can hold personal
// data. A failed command marks its span failed.
func TracingMonitor() *event.CommandMonitor {
	m := &monitor{}
	return &event.CommandMonitor{Started: m.started, Succeeded: m.succeeded, Failed: m.failed}
}

type monitor struct {
	spans sync.Map // spanKey -> trace.Span
}

type spanKey struct {
	conn string
	req  int64
}

func (m *monitor) started(ctx context.Context, e *event.CommandStartedEvent) {
	if !trace.SpanFromContext(ctx).IsRecording() {
		return
	}
	coll := collection(e.CommandName, e.Command)
	name := e.CommandName
	if coll != "" {
		name += " " + coll
	}
	_, span := otelapi.Tracer(traceScope).Start(ctx, name,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNameMongoDB,
			semconv.DBNamespace(e.DatabaseName),
			semconv.DBOperationName(e.CommandName),
			semconv.DBCollectionName(coll),
		))
	m.spans.Store(spanKey{e.ConnectionID, e.RequestID}, span)
}

func (m *monitor) succeeded(_ context.Context, e *event.CommandSucceededEvent) {
	if s, ok := m.spans.LoadAndDelete(spanKey{e.ConnectionID, e.RequestID}); ok {
		s.(trace.Span).End()
	}
}

func (m *monitor) failed(_ context.Context, e *event.CommandFailedEvent) {
	s, ok := m.spans.LoadAndDelete(spanKey{e.ConnectionID, e.RequestID})
	if !ok {
		return
	}
	span := s.(trace.Span)
	span.RecordError(e.Failure)
	span.SetStatus(codes.Error, e.Failure.Error())
	span.SetAttributes(semconv.ErrorTypeKey.String(errorType(e.Failure)))
	span.End()
}

// errorType is the server's error code name ("Unauthorized"), or its
// code, or "_OTHER" for errors without one (network, timeout).
func errorType(err error) string {
	var se xdriver.Error
	switch {
	case !errors.As(err, &se):
		return "_OTHER"
	case se.Name != "":
		return se.Name
	}
	return strconv.Itoa(int(se.Code))
}

// collection returns the collection a command works on: the value of the
// command's first field ({find: "orders"}), or the collection field of
// getMore. Commands without one (ping, endSessions) return "".
func collection(cmd string, doc bson.Raw) string {
	if cmd == "getMore" {
		v, _ := doc.Lookup("collection").StringValueOK()
		return v
	}
	elems, err := doc.Elements()
	if err != nil || len(elems) == 0 {
		return ""
	}
	v, _ := elems[0].Value().StringValueOK()
	return v
}
