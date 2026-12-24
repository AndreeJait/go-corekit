package otel_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	otelapi "go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/httpx"
	"github.com/AndreeJait/go-corekit/logger"
	otelkit "github.com/AndreeJait/go-corekit/otel"
	"github.com/AndreeJait/go-corekit/pubsub"
	"github.com/AndreeJait/go-corekit/pubsub/memory"
)

// setup installs providers that record into memory. Tests in this package
// share the global providers, so they do not run in parallel.
func setup(t *testing.T) (*tracetest.InMemoryExporter, *sdkmetric.ManualReader) {
	t.Helper()
	spans := tracetest.NewInMemoryExporter()
	reader := sdkmetric.NewManualReader()
	tel, err := otelkit.Setup(context.Background(), otelkit.Config{ServiceName: "orders", SampleRatio: 1},
		otelkit.WithSpanExporter(spans), otelkit.WithMetricReader(reader))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tel.Shutdown(context.Background()) })
	return spans, reader
}

func byName(t *testing.T, spans tracetest.SpanStubs, name string) tracetest.SpanStub {
	t.Helper()
	for _, s := range spans {
		if s.Name == name {
			return s
		}
	}
	var names []string
	for _, s := range spans {
		names = append(names, s.Name)
	}
	t.Fatalf("no span %q in %v", name, names)
	return tracetest.SpanStub{}
}

func byKind(t *testing.T, spans tracetest.SpanStubs, kind trace.SpanKind) tracetest.SpanStub {
	t.Helper()
	for _, s := range spans {
		if s.SpanKind == kind {
			return s
		}
	}
	t.Fatalf("no %v span", kind)
	return tracetest.SpanStub{}
}

func TestSetupConfig(t *testing.T) {
	ctx := context.Background()
	if _, err := otelkit.Setup(ctx, otelkit.Config{}); err == nil {
		t.Error("no ServiceName: want error")
	}
	if _, err := otelkit.Setup(ctx, otelkit.Config{ServiceName: "x", TracesExporter: "zipkin"}); err == nil {
		t.Error("unknown traces exporter: want error")
	}
	if _, err := otelkit.Setup(ctx, otelkit.Config{ServiceName: "x", TracesExporter: "none", MetricsExporter: "jaeger"}); err == nil {
		t.Error("unknown metrics exporter: want error")
	}
	for _, exp := range []string{otelkit.ExporterNone, otelkit.ExporterConsole, otelkit.ExporterOTLP} {
		tel, err := otelkit.Setup(ctx, otelkit.Config{ServiceName: "x", TracesExporter: exp, MetricsExporter: exp,
			Endpoint: "http://127.0.0.1:1"})
		if err != nil {
			t.Fatalf("%s: %v", exp, err)
		}
		sctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_ = tel.Shutdown(sctx) // otlp to a closed port fails to flush; it must not hang
		cancel()
	}
}

func TestResource(t *testing.T) {
	spans := tracetest.NewInMemoryExporter()
	tel, err := otelkit.Setup(context.Background(), otelkit.Config{
		ServiceName: "orders", ServiceVersion: "1.2.3", Environment: "staging", SampleRatio: 1,
	}, otelkit.WithSpanExporter(spans), otelkit.WithMetricReader(sdkmetric.NewManualReader()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tel.Shutdown(context.Background()) }()
	_, span := tel.TracerProvider.Tracer("t").Start(context.Background(), "x")
	span.End()
	attrs := map[string]string{}
	for _, kv := range spans.GetSpans()[0].Resource.Attributes() {
		attrs[string(kv.Key)] = kv.Value.String()
	}
	for k, v := range map[string]string{"service.name": "orders", "service.version": "1.2.3", "deployment.environment.name": "staging"} {
		if attrs[k] != v {
			t.Errorf("resource %s = %q, want %q", k, attrs[k], v)
		}
	}
}

func TestSampleRatioZeroRecordsNothing(t *testing.T) {
	spans := tracetest.NewInMemoryExporter()
	tel, err := otelkit.Setup(context.Background(), otelkit.Config{ServiceName: "x", SampleRatio: 0},
		otelkit.WithSpanExporter(spans), otelkit.WithMetricReader(sdkmetric.NewManualReader()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tel.Shutdown(context.Background()) }()
	_, span := tel.TracerProvider.Tracer("t").Start(context.Background(), "x")
	span.End()
	if n := len(spans.GetSpans()); n != 0 {
		t.Fatalf("%d spans recorded at ratio 0", n)
	}
}

// Client transport → server middleware: one trace, the server span is a
// child of the client span, and the request is measured.
func TestHTTPClientToServer(t *testing.T) {
	spans, reader := setup(t)
	srv := httptest.NewServer(httpx.Chain(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}), otelkit.HTTPMiddleware(), httpx.RequestID()))
	defer srv.Close()

	client := &http.Client{Transport: otelkit.HTTPTransport(nil)}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/orders", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	server, clientSpan := byKind(t, spans.GetSpans(), trace.SpanKindServer), byKind(t, spans.GetSpans(), trace.SpanKindClient)
	if server.Name != "POST" {
		t.Fatalf("server span name %q, want the method", server.Name)
	}
	if server.SpanContext.TraceID() != clientSpan.SpanContext.TraceID() || server.Parent.SpanID() != clientSpan.SpanContext.SpanID() {
		t.Fatal("server span is not a child of the client span")
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	if !hasMetric(rm, "http.server.request.duration") {
		t.Fatal("no http.server.request.duration metric")
	}
}

func hasMetric(rm metricdata.ResourceMetrics, name string) bool {
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name == name {
				return true
			}
		}
	}
	return false
}

func TestHTTPContinuesCallerTrace(t *testing.T) {
	spans, _ := setup(t)
	h := otelkit.HTTPMiddleware()(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	h.ServeHTTP(httptest.NewRecorder(), req)
	s := byName(t, spans.GetSpans(), "GET")
	if s.SpanContext.TraceID().String() != "4bf92f3577b34da6a3ce929d0e0e4736" || s.Parent.SpanID().String() != "00f067aa0ba902b7" {
		t.Fatalf("trace %s parent %s", s.SpanContext.TraceID(), s.Parent.SpanID())
	}
}

func TestLogHandler(t *testing.T) {
	spans, _ := setup(t)
	var buf bytes.Buffer
	log := slog.New(otelkit.LogHandler(slog.NewJSONHandler(&buf, nil))).With("app", "orders").WithGroup("g")

	log.InfoContext(context.Background(), "no span")
	h := otelkit.HTTPMiddleware()(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		log.InfoContext(r.Context(), "in span")
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	var first, second map[string]any
	_ = json.Unmarshal([]byte(lines[0]), &first)
	_ = json.Unmarshal([]byte(lines[1]), &second)
	if first["trace_id"] != nil {
		t.Errorf("trace_id without a span: %v", first)
	}
	s := byName(t, spans.GetSpans(), "GET")
	g, _ := second["g"].(map[string]any) // attrs added in Handle land in the open group
	if g["trace_id"] != s.SpanContext.TraceID().String() || g["span_id"] != s.SpanContext.SpanID().String() {
		t.Fatalf("log %v, span %s/%s", second, s.SpanContext.TraceID(), s.SpanContext.SpanID())
	}
}

// HTTP request → publish → consume: one trace (T5.4, in memory; the Kafka
// version is in otel/e2e).
func TestHTTPToConsumerOneTrace(t *testing.T) {
	spans, _ := setup(t)
	broker := memory.New()
	pub := otelkit.Publisher(broker)

	h := otelkit.HTTPMiddleware()(httpx.Handle(func(_ http.ResponseWriter, r *http.Request) error {
		return pub.Publish(r.Context(), pubsub.Message{Topic: "orders.created", ID: "m-1", Payload: []byte(`{}`),
			Headers: map[string]string{"source": "api"}})
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/orders", nil))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	consumed := make(chan pubsub.Message, 1)
	go func() {
		_ = broker.Subscribe(ctx, "orders.created", pubsub.Chain(func(_ context.Context, m pubsub.Message) error {
			consumed <- m
			cancel()
			return nil
		}, otelkit.Consume()))
	}()
	var msg pubsub.Message
	select {
	case msg = <-consumed:
	case <-time.After(5 * time.Second):
		t.Fatal("message not consumed")
	}
	if msg.Headers["source"] != "api" || msg.Headers["traceparent"] == "" {
		t.Fatalf("headers = %v", msg.Headers)
	}
	time.Sleep(50 * time.Millisecond) // the consumer span ends after the handler returns

	got := spans.GetSpans()
	server, send, process := byName(t, got, "POST"), byName(t, got, "send orders.created"), byName(t, got, "process orders.created")
	if send.SpanKind != trace.SpanKindProducer || process.SpanKind != trace.SpanKindConsumer {
		t.Fatalf("kinds: send %v, process %v", send.SpanKind, process.SpanKind)
	}
	tid := server.SpanContext.TraceID()
	if send.SpanContext.TraceID() != tid || process.SpanContext.TraceID() != tid {
		t.Fatal("not one trace")
	}
	if send.Parent.SpanID() != server.SpanContext.SpanID() || process.Parent.SpanID() != send.SpanContext.SpanID() {
		t.Fatal("wrong parent chain: want server → send → process")
	}
}

func TestPublisherDoesNotModifyCallerHeaders(t *testing.T) {
	setup(t)
	h := map[string]string{"a": "1"}
	if err := otelkit.Publisher(memory.New()).Publish(context.Background(), pubsub.Message{Topic: "t", Headers: h}); err != nil {
		t.Fatal(err)
	}
	if len(h) != 1 {
		t.Fatalf("caller headers changed: %v", h)
	}
}

type failingPublisher struct{}

func (failingPublisher) Publish(context.Context, ...pubsub.Message) error {
	return errors.New("broker down")
}

func TestErrorsMarkSpans(t *testing.T) {
	spans, _ := setup(t)
	_ = otelkit.Publisher(failingPublisher{}).Publish(context.Background(), pubsub.Message{Topic: "t"})
	h := otelkit.Consume()(func(context.Context, pubsub.Message) error { return errors.New("bad payload") })
	_ = h(context.Background(), pubsub.Message{Topic: "t"})

	for _, name := range []string{"send t", "process t"} {
		if s := byName(t, spans.GetSpans(), name); s.Status.Code.String() != "Error" {
			t.Errorf("%s status = %v, want Error", name, s.Status.Code)
		}
	}
}

var _ sdktrace.SpanExporter = (*tracetest.InMemoryExporter)(nil)

func ExampleLogHandler() {
	log := slog.New(otelkit.LogHandler(slog.NewTextHandler(io.Discard, nil)))
	log.Info("records logged with a span in the context get trace_id and span_id")
}

// HTTPMiddleware stores the trace id for the root module: an error written
// by httpx.WriteError carries it, and a log line through LogHandler and a
// logger.New handler has it once (H17).
func TestTraceIDInErrorsAndLogs(t *testing.T) {
	spans, _ := setup(t)
	var buf bytes.Buffer
	base, err := logger.New(logger.Options{Writer: &buf})
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(otelkit.LogHandler(base.Handler()))
	h := httpx.Chain(httpx.Handle(func(_ http.ResponseWriter, r *http.Request) error {
		log.InfoContext(r.Context(), "handling")
		return errs.New(errs.NotFound, "order 7")
	}), otelkit.HTTPMiddleware(), httpx.RequestID())

	r := httptest.NewRequest(http.MethodGet, "/orders/7", nil)
	r.Header.Set(httpx.RequestIDHeader, "my-id") // a client-sent request id does not hide the trace id
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	traceID := byName(t, spans.GetSpans(), "GET").SpanContext.TraceID().String()
	var body httpx.ErrorBody
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.TraceID != traceID || w.Header().Get(httpx.TraceIDHeader) != traceID || body.Error.RequestID != "my-id" {
		t.Fatalf("body %s, X-Trace-ID %q, want trace id %s and request id my-id", w.Body, w.Header().Get(httpx.TraceIDHeader), traceID)
	}
	if n := strings.Count(buf.String(), `"trace_id"`); n != 1 || !strings.Contains(buf.String(), traceID) {
		t.Fatalf("trace_id written %d times: %s", n, buf.String())
	}
}

// BenchmarkHTTPMiddleware records the cost of the middleware per request,
// with a recording provider and no exporter.
func BenchmarkHTTPMiddleware(b *testing.B) {
	tp := sdktrace.NewTracerProvider()
	otelapi.SetTracerProvider(tp)
	h := otelkit.HTTPMiddleware()(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	b.ReportAllocs()
	for b.Loop() {
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
}

// metricRoute returns the http.route attribute of the first
// http.server.request.duration point, and whether it was set.
func metricRoute(t *testing.T, reader *sdkmetric.ManualReader) (string, bool) {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if h, ok := m.Data.(metricdata.Histogram[float64]); ok && m.Name == "http.server.request.duration" {
				v, ok := h.DataPoints[0].Attributes.Value("http.route")
				return v.AsString(), ok
			}
		}
	}
	t.Fatal("no http.server.request.duration metric")
	return "", false
}

func TestHTTPRouteInSpanAndMetric(t *testing.T) {
	cases := []struct {
		name, pattern, path, wantSpan, wantRoute string
	}{
		{"method pattern", "GET /orders/{id}", "/orders/42", "GET /orders/{id}", "/orders/{id}"},
		{"plain pattern", "/health", "/health", "GET /health", "/health"},
		{"no route", "/orders/{id}", "/other", "GET", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spans, reader := setup(t)
			mux := http.NewServeMux()
			mux.HandleFunc(tc.pattern, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
			srv := httptest.NewServer(httpx.Chain(mux, otelkit.HTTPMiddleware()))
			defer srv.Close()
			resp, err := http.Get(srv.URL + tc.path)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			srv.Close() // waits for the handler, so the span has ended

			s := byKind(t, spans.GetSpans(), trace.SpanKindServer)
			if s.Name != tc.wantSpan {
				t.Errorf("span name = %q, want %q", s.Name, tc.wantSpan)
			}
			route, ok := metricRoute(t, reader)
			if route != tc.wantRoute || ok != (tc.wantRoute != "") {
				t.Errorf("metric http.route = %q (set %v), want %q", route, ok, tc.wantRoute)
			}
		})
	}
}

func instanceID(t *testing.T) string {
	t.Helper()
	spans := tracetest.NewInMemoryExporter()
	tel, err := otelkit.Setup(context.Background(), otelkit.Config{ServiceName: "orders", SampleRatio: 1},
		otelkit.WithSpanExporter(spans), otelkit.WithMetricReader(sdkmetric.NewManualReader()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tel.Shutdown(context.Background()) }()
	_, span := tel.TracerProvider.Tracer("t").Start(context.Background(), "x")
	span.End()
	v, _ := spans.GetSpans()[0].Resource.Set().Value("service.instance.id")
	return v.AsString()
}

func TestServiceInstanceID(t *testing.T) {
	a, b := instanceID(t), instanceID(t)
	if a == "" || a == b {
		t.Fatalf("service.instance.id = %q and %q, want two different ids", a, b)
	}
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "service.instance.id=orders-7d9f-x2")
	if got := instanceID(t); got != "orders-7d9f-x2" {
		t.Fatalf("service.instance.id = %q, want the one from OTEL_RESOURCE_ATTRIBUTES", got)
	}
}

// The template's shape: middleware that copies the request (RequestID)
// between HTTPMiddleware and an outer mux that hands /v1/ to an inner mux.
// Route around each mux carries the innermost route through the copies.
func TestHTTPRouteThroughCopyingMiddlewareAndNestedMuxes(t *testing.T) {
	for _, withRoute := range []bool{false, true} {
		spans, reader := setup(t)
		wrap := func(h http.Handler) http.Handler { return h }
		if withRoute {
			wrap = otelkit.Route
		}
		inner := http.NewServeMux()
		inner.HandleFunc("GET /v1/orders/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
		outer := http.NewServeMux()
		outer.Handle("/v1/", httpx.Chain(wrap(inner), httpx.Timeout(time.Second)))
		srv := httptest.NewServer(httpx.Chain(wrap(outer), otelkit.HTTPMiddleware(), httpx.RequestID()))
		resp, err := http.Get(srv.URL + "/v1/orders/42")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		srv.Close()

		name := byKind(t, spans.GetSpans(), trace.SpanKindServer).Name
		route, _ := metricRoute(t, reader)
		wantName, wantRoute := "GET", ""
		if withRoute {
			wantName, wantRoute = "GET /v1/orders/{id}", "/v1/orders/{id}"
		}
		if name != wantName || route != wantRoute {
			t.Errorf("Route %v: span %q, http.route %q; want %q, %q", withRoute, name, route, wantName, wantRoute)
		}
	}
}
