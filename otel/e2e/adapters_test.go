package e2e_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"testing"
	"time"

	"github.com/XSAM/otelsql"
	"github.com/redis/go-redis/extra/redisotel/v9"
	goredis "github.com/redis/go-redis/v9"
	otelapi "go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	cacheredis "github.com/AndreeJait/go-corekit/cache/redis"
	idemredis "github.com/AndreeJait/go-corekit/idempotency/redis"
	otelkit "github.com/AndreeJait/go-corekit/otel"
	"github.com/AndreeJait/go-corekit/pubsub"
	"github.com/AndreeJait/go-corekit/pubsub/redisstream"
	schedredis "github.com/AndreeJait/go-corekit/scheduler/redis"
	"github.com/AndreeJait/go-corekit/sql/mysql"
)

// redisClient returns a client traced through tp.
func redisClient(t *testing.T, tp trace.TracerProvider) *goredis.Client {
	t.Helper()
	opts, err := goredis.ParseURL(redisURL)
	if err != nil {
		t.Fatal(err)
	}
	rdb := goredis.NewClient(opts)
	t.Cleanup(func() { _ = rdb.Close() })
	if err := redisotel.InstrumentTracing(rdb, redisotel.WithTracerProvider(tp)); err != nil {
		t.Fatal(err)
	}
	return rdb
}

// inTrace counts the spans that are direct children of parent, and those
// outside parent's trace.
func inTrace(spans tracetest.SpanStubs, parent trace.Span) (children, outside int) {
	for _, s := range spans {
		if s.SpanContext.TraceID() != parent.SpanContext().TraceID() {
			outside++
		}
		if s.Parent.SpanID() == parent.SpanContext().SpanID() {
			children++
		}
	}
	return children, outside
}

// T9.4: the four Redis adapters share one client, so one redisotel hook
// traces them all. With ChildSpansOnly, their commands are children of the
// request span and an idle stream subscriber records nothing.
func TestRedisAdapters(t *testing.T) {
	spans := setup(t)
	rdb := redisClient(t, otelkit.ChildSpansOnly(otelapi.GetTracerProvider()))

	ctx, req := otelapi.Tracer("e2e").Start(context.Background(), "POST /orders")
	if err := cacheredis.New(rdb).Set(ctx, "order:1", []byte("v"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, _, err := idemredis.New(rdb).Claim(ctx, "idem:1", time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := schedredis.New(rdb).Lock(ctx, "scheduler:job:1", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := redisstream.NewPublisher(rdb).Publish(ctx, pubsub.Message{Topic: "orders.created", Payload: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	failErr := rdb.Do(ctx, "NOSUCHCOMMAND").Err()
	req.End()

	got := spans.GetSpans()
	// 6 commands: SET, the idempotency and lock scripts, XADD, the failing
	// one; redisotel also nests dial spans under the first ones.
	children, outside := inTrace(got, req)
	if children < 5 || outside != 0 {
		t.Fatalf("got %d children and %d spans outside the request's trace (of %d); want every Redis command under the request", children, outside, len(got))
	}
	bad := must(t, got, "failed command", func(s tracetest.SpanStub) bool { return s.Name == "nosuchcommand" })
	if failErr == nil || bad.Status.Code.String() != "Error" {
		t.Errorf("failed command: err %v, span status %v; want an error span", failErr, bad.Status.Code)
	}

	// An idle subscriber blocks on XREADGROUP once a second.
	idle := func(rdb *goredis.Client) int {
		spans.Reset()
		sctx, cancel := context.WithTimeout(context.Background(), 3500*time.Millisecond)
		defer cancel()
		_ = redisstream.NewSubscriber(rdb, "e2e").Subscribe(sctx, "idle.topic", func(context.Context, pubsub.Message) error { return nil })
		return len(spans.GetSpans())
	}
	plain := idle(redisClient(t, otelapi.GetTracerProvider()))
	quiet := idle(rdb)
	t.Logf("idle subscriber for 3.5 s: %d spans with plain redisotel, %d with ChildSpansOnly", plain, quiet)
	if quiet != 0 || plain == 0 {
		t.Fatalf("idle subscriber: %d spans with ChildSpansOnly (want 0), %d without (want > 0)", quiet, plain)
	}
}

// T9.4: mysql.Open with otelsql through WithOpenDB.
func TestMySQLTracing(t *testing.T) {
	spans := setup(t)
	tp := otelkit.ChildSpansOnly(otelapi.GetTracerProvider())
	db, err := mysql.Open(context.Background(), mysql.Config{DSN: mysqlDSN}, mysql.WithOpenDB(func(c driver.Connector) *sql.DB {
		return otelsql.OpenDB(c, otelsql.WithTracerProvider(tp), otelsql.WithSpanOptions(otelsql.SpanOptions{OmitConnResetSession: true}))
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if n := len(spans.GetSpans()); n != 0 {
		t.Fatalf("Open's ping left %d spans, want 0 (no parent)", n)
	}

	ctx, req := otelapi.Tracer("e2e").Start(context.Background(), "GET /orders/{id}")
	var one int
	if err := db.QueryRowContext(ctx, "SELECT 1").Scan(&one); err != nil {
		t.Fatal(err)
	}
	_, qErr := db.ExecContext(ctx, "SELECT * FROM no_such_table")
	req.End()

	got := spans.GetSpans()
	q := must(t, got, "query", func(s tracetest.SpanStub) bool {
		return hasAttr(s, "db.statement", "SELECT 1") || hasAttr(s, "db.query.text", "SELECT 1")
	})
	if q.Parent.SpanID() != req.SpanContext().SpanID() {
		t.Error("the query span is not a child of the request")
	}
	bad := must(t, got, "failed query", func(s tracetest.SpanStub) bool { return s.Status.Code.String() == "Error" })
	if qErr == nil || bad.Parent.SpanID() != req.SpanContext().SpanID() {
		t.Errorf("failed query: err %v; want an error span under the request", qErr)
	}
}

func hasAttr(s tracetest.SpanStub, key, want string) bool {
	set := attribute.NewSet(s.Attributes...)
	v, ok := set.Value(attribute.Key(key))
	return ok && v.AsString() == want
}
