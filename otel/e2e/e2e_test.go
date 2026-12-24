package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	connectrpc "connectrpc.com/connect"
	"connectrpc.com/grpchealth"
	"connectrpc.com/otelconnect"
	"github.com/exaring/otelpgx"
	"github.com/testcontainers/testcontainers-go"
	tckafka "github.com/testcontainers/testcontainers-go/modules/kafka"
	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
	"github.com/testcontainers/testcontainers-go/wait"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"github.com/AndreeJait/go-corekit/health"
	"github.com/AndreeJait/go-corekit/httpx"
	otelkit "github.com/AndreeJait/go-corekit/otel"
	"github.com/AndreeJait/go-corekit/pubsub"
	"github.com/AndreeJait/go-corekit/pubsub/kafka"
	connectkit "github.com/AndreeJait/go-corekit/rpc/connect"
	"github.com/AndreeJait/go-corekit/sql/postgres"
)

var (
	pgURL    string
	brokers  []string
	redisURL string
	mysqlDSN string
)

func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		log.Print("-short: skipping integration tests (they need Docker)")
		os.Exit(0)
	}
	ctx := context.Background()
	var pg *tcpostgres.PostgresContainer
	var kc *tckafka.KafkaContainer
	var pgErr, kErr error
	var wg sync.WaitGroup
	wg.Go(func() {
		pg, pgErr = tcpostgres.Run(ctx, "postgres:17-alpine", tcpostgres.BasicWaitStrategies(),
			tcpostgres.WithDatabase("e2e"), tcpostgres.WithUsername("e2e"), tcpostgres.WithPassword("e2e"))
		if pgErr == nil {
			pgURL, pgErr = pg.ConnectionString(ctx, "sslmode=disable")
		}
	})
	wg.Go(func() {
		kc, kErr = tckafka.Run(ctx, "confluentinc/confluent-local:7.5.0", tckafka.WithClusterID("corekit-e2e"))
		if kErr == nil {
			brokers, kErr = kc.Brokers(ctx)
		}
	})
	var rc *tcredis.RedisContainer
	var mc *tcmysql.MySQLContainer
	var rErr, mErr error
	wg.Go(func() {
		rc, rErr = tcredis.Run(ctx, "redis:7-alpine")
		if rErr == nil {
			redisURL, rErr = rc.ConnectionString(ctx)
		}
	})
	wg.Go(func() {
		mc, mErr = tcmysql.Run(ctx, "mysql:8.4",
			// The default 60 s is too short for a first boot on a busy host; both
			// the outer deadline and the log wait need raising (as in outbox/mysql).
			testcontainers.WithWaitStrategyAndDeadline(3*time.Minute,
				wait.ForLog("port: 3306  MySQL Community Server").WithStartupTimeout(3*time.Minute)))
		if mErr == nil {
			mysqlDSN, mErr = mc.ConnectionString(ctx)
		}
	})
	wg.Wait()
	if pgErr != nil || kErr != nil || rErr != nil || mErr != nil {
		log.Fatalf("start containers: postgres %v, kafka %v, redis %v, mysql %v", pgErr, kErr, rErr, mErr)
	}
	code := m.Run()
	for _, c := range []testcontainers.Container{pg, kc, rc, mc} {
		_ = testcontainers.TerminateContainer(c)
	}
	os.Exit(code)
}

// setup installs providers that record spans in memory. The tests share the
// global providers, so they do not run in parallel.
func setup(t *testing.T) *tracetest.InMemoryExporter {
	t.Helper()
	spans := tracetest.NewInMemoryExporter()
	tel, err := otelkit.Setup(context.Background(), otelkit.Config{ServiceName: "e2e", SampleRatio: 1},
		otelkit.WithSpanExporter(spans), otelkit.WithMetricReader(sdkmetric.NewManualReader()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tel.Shutdown(context.Background()) })
	return spans
}

func find(spans tracetest.SpanStubs, match func(tracetest.SpanStub) bool) (tracetest.SpanStub, bool) {
	for _, s := range spans {
		if match(s) {
			return s, true
		}
	}
	return tracetest.SpanStub{}, false
}

func must(t *testing.T, spans tracetest.SpanStubs, what string, match func(tracetest.SpanStub) bool) tracetest.SpanStub {
	t.Helper()
	s, ok := find(spans, match)
	if !ok {
		var names []string
		for _, s := range spans {
			names = append(names, s.Name+"("+s.SpanKind.String()+")")
		}
		t.Fatalf("no %s span in %v", what, names)
	}
	return s
}

func kind(k trace.SpanKind) func(tracetest.SpanStub) bool {
	return func(s tracetest.SpanStub) bool { return s.SpanKind == k }
}

// T5.3: HTTP → service → Postgres in one trace, seen by a test exporter.
func TestHTTPToPostgres(t *testing.T) {
	spans := setup(t)
	pool, err := postgres.Open(t.Context(), postgres.Config{URL: pgURL}, postgres.WithTracer(otelpgx.NewTracer()))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	getOrder := func(ctx context.Context, id int) (int, error) { // the service layer
		var got int
		err := pool.QueryRow(ctx, "SELECT $1::int", id).Scan(&got)
		return got, err
	}
	h := httpx.Chain(httpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
		id, err := getOrder(r.Context(), 7)
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]int{"id": id})
		return nil
	}), otelkit.HTTPMiddleware(), httpx.RequestID())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/orders/7", nil))
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}

	got := spans.GetSpans()
	server := must(t, got, "HTTP server", kind(trace.SpanKindServer))
	query := must(t, got, "SELECT query", func(s tracetest.SpanStub) bool {
		return s.SpanKind == trace.SpanKindClient && s.SpanContext.TraceID() == server.SpanContext.TraceID()
	})
	if query.Parent.SpanID() != server.SpanContext.SpanID() {
		t.Fatalf("query span %q is not a child of the HTTP span", query.Name)
	}
}

// syncBuffer is shared by the logger and the test.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// logTraceID returns the trace_id of the first JSON log line with msg.
func logTraceID(t *testing.T, logs, msg string) string {
	t.Helper()
	for line := range strings.Lines(logs) {
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil && m["msg"] == msg {
			id, _ := m["trace_id"].(string)
			return id
		}
	}
	t.Fatalf("no log line %q in:\n%s", msg, logs)
	return ""
}

// T5.4: HTTP → Kafka → consumer in one trace, and the consumer's log line
// carries the trace id.
func TestHTTPToKafkaToConsumer(t *testing.T) {
	spans := setup(t)
	buf := &syncBuffer{}
	logger := slog.New(otelkit.LogHandler(slog.NewJSONHandler(buf, nil)))
	cfg := kafka.Config{Brokers: brokers, Group: "e2e", AutoCreateTopics: true}
	topic := "orders.created.e2e"

	kp, err := kafka.NewPublisher(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer kp.Close()
	pub := otelkit.Publisher(kp)

	h := httpx.Chain(httpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
		if err := pub.Publish(r.Context(), pubsub.Message{Topic: topic, Key: "o-1", Payload: []byte(`{"id":"o-1"}`)}); err != nil {
			return err
		}
		w.WriteHeader(http.StatusAccepted)
		return nil
	}), otelkit.HTTPMiddleware(), httpx.RequestID())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/orders", nil))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	done := make(chan struct{})
	var once sync.Once
	sub := kafka.NewSubscriber(cfg)
	subErr := make(chan error, 1)
	go func() {
		subErr <- sub.Subscribe(ctx, topic, pubsub.Chain(func(ctx context.Context, msg pubsub.Message) error {
			logger.InfoContext(ctx, "order created", "id", string(msg.Payload))
			once.Do(func() { close(done) })
			return nil
		}, otelkit.Consume()))
	}()
	select {
	case <-done:
	case err := <-subErr:
		t.Fatalf("Subscribe: %v", err)
	case <-ctx.Done():
		t.Fatal("message not consumed")
	}
	cancel()
	if err := <-subErr; err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	got := spans.GetSpans()
	server := must(t, got, "HTTP server", kind(trace.SpanKindServer))
	send := must(t, got, "producer", kind(trace.SpanKindProducer))
	process := must(t, got, "consumer", kind(trace.SpanKindConsumer))
	tid := server.SpanContext.TraceID()
	if send.SpanContext.TraceID() != tid || process.SpanContext.TraceID() != tid {
		t.Fatalf("not one trace: server %s, send %s, process %s", tid, send.SpanContext.TraceID(), process.SpanContext.TraceID())
	}
	if send.Parent.SpanID() != server.SpanContext.SpanID() || process.Parent.SpanID() != send.SpanContext.SpanID() {
		t.Fatal("wrong parent chain: want HTTP server → send → process")
	}
	if id := logTraceID(t, buf.String(), "order created"); id != tid.String() {
		t.Fatalf("consumer log trace_id %q, want %s", id, tid)
	}
}

// Connect: otelconnect next to connectkit's interceptors gives one trace
// from client to server, and server logs carry the trace id.
func TestConnectClientToServer(t *testing.T) {
	spans := setup(t)
	buf := &syncBuffer{}
	logger := slog.New(otelkit.LogHandler(slog.NewJSONHandler(buf, nil)))

	// Between our own services the caller's trace is trusted; at a public
	// edge leave WithTrustRemote out (the server span then only links it).
	serverOtel, err := otelconnect.NewInterceptor(otelconnect.WithTrustRemote())
	if err != nil {
		t.Fatal(err)
	}
	checks := health.New()
	checks.Add("db", func(ctx context.Context) error {
		logger.InfoContext(ctx, "checking db")
		return nil
	})
	mux := http.NewServeMux()
	mux.Handle(grpchealth.NewHandler(connectkit.HealthChecker(checks),
		connectrpc.WithInterceptors(serverOtel), // first: the span covers the rest
		connectkit.ServerOptions(logger, 5*time.Second)))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- connectkit.NewServer("", mux).Serve(ctx, ln) }()
	defer func() {
		stop()
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	}()

	clientOtel, err := otelconnect.NewInterceptor()
	if err != nil {
		t.Fatal(err)
	}
	hc := connectkit.NewHTTPClient()
	defer hc.CloseIdleConnections()
	client := connectrpc.NewClient[healthpb.HealthCheckRequest, healthpb.HealthCheckResponse](hc,
		"http://"+ln.Addr().String()+"/grpc.health.v1.Health/Check",
		connectrpc.WithGRPC(), connectrpc.WithInterceptors(clientOtel), connectkit.ClientOptions(5*time.Second))
	res, err := client.CallUnary(context.Background(), connectrpc.NewRequest(&healthpb.HealthCheckRequest{}))
	if err != nil || res.Msg.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("health: %v %v", res, err)
	}

	got := spans.GetSpans()
	clientSpan := must(t, got, "RPC client", kind(trace.SpanKindClient))
	server := must(t, got, "RPC server", kind(trace.SpanKindServer))
	if server.SpanContext.TraceID() != clientSpan.SpanContext.TraceID() || server.Parent.SpanID() != clientSpan.SpanContext.SpanID() {
		t.Fatal("server span is not a child of the client span")
	}
	if id := logTraceID(t, buf.String(), "checking db"); id != server.SpanContext.TraceID().String() {
		t.Fatalf("handler log trace_id %q, want %s", id, server.SpanContext.TraceID())
	}
	if id := logTraceID(t, buf.String(), "rpc request"); id != server.SpanContext.TraceID().String() {
		t.Fatalf("access log trace_id %q, want %s", id, server.SpanContext.TraceID())
	}
}
