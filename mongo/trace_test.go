package mongo_test

import (
	"context"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	otelapi "go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/AndreeJait/go-corekit/mongo"
)

func TestTracing(t *testing.T) {
	spans := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(spans))
	prev := otelapi.GetTracerProvider()
	otelapi.SetTracerProvider(tp)
	t.Cleanup(func() { otelapi.SetTracerProvider(prev) })

	c, err := mongo.Open(t.Context(), mongo.Config{URI: uri, ConnectTimeout: 10 * time.Second}, mongo.WithTracing())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Disconnect(context.Background()) }()
	coll := c.Database("test").Collection("traced")

	// No parent span: no command span (Open's ping above left none either).
	if _, err := coll.InsertOne(t.Context(), bson.D{{Key: "_id", Value: "a"}}); err != nil {
		t.Fatal(err)
	}
	if n := len(spans.GetSpans()); n != 0 {
		t.Fatalf("got %d spans without a parent, want 0", n)
	}

	ctx, parent := tp.Tracer("t").Start(t.Context(), "GET /orders/{id}")
	if err := coll.FindOne(ctx, bson.D{{Key: "_id", Value: "a"}}).Err(); err != nil {
		t.Fatal(err)
	}
	// A command the server rejects.
	_ = c.Database("test").RunCommand(ctx, bson.D{{Key: "noSuchCommand", Value: 1}}).Err()
	parent.End()

	got := map[string]tracetest.SpanStub{}
	for _, s := range spans.GetSpans() {
		got[s.Name] = s
	}
	find, ok := got["find traced"]
	if !ok {
		t.Fatalf("no span \"find traced\" in %v", got)
	}
	if find.Parent.SpanID() != parent.SpanContext().SpanID() {
		t.Error("find is not a child of the request span")
	}
	attrs := attribute.NewSet(find.Attributes...)
	for k, want := range map[attribute.Key]string{"db.system.name": "mongodb", "db.namespace": "test", "db.operation.name": "find", "db.collection.name": "traced"} {
		if v, _ := attrs.Value(k); v.AsString() != want {
			t.Errorf("%s = %q, want %q", k, v.AsString(), want)
		}
	}
	bad, ok := got["noSuchCommand"]
	if !ok {
		t.Fatalf("no span for the failed command in %v", got)
	}
	if bad.Status.Code.String() != "Error" {
		t.Errorf("failed command status = %v, want Error", bad.Status.Code)
	}
	badAttrs := attribute.NewSet(bad.Attributes...)
	if v, _ := badAttrs.Value("error.type"); v.AsString() != "CommandNotFound" {
		t.Errorf("error.type = %q, want CommandNotFound", v.AsString())
	}
}
