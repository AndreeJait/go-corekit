package connect_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	connectrpc "connectrpc.com/connect"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	reflectionpb "google.golang.org/grpc/reflection/grpc_reflection_v1"
	"google.golang.org/grpc/status"

	"github.com/AndreeJait/go-corekit/auth"
	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/health"
	"github.com/AndreeJait/go-corekit/httpx"
	"github.com/AndreeJait/go-corekit/logger"
	connectkit "github.com/AndreeJait/go-corekit/rpc/connect"
	greetv1 "github.com/AndreeJait/go-corekit/rpc/connect/internal/testpb/greet/v1"
	"github.com/AndreeJait/go-corekit/rpc/connect/internal/testpb/greet/v1/greetv1connect"
	"github.com/AndreeJait/go-corekit/validate"
)

// greeter is the service under test. It returns errs kinds, as service
// code does, never connect errors.
type greeter struct {
	mu     sync.Mutex
	lastID string // request id seen by the last call
}

func (g *greeter) seen(ctx context.Context) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.lastID = logger.RequestID(ctx)
}

func (g *greeter) last() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastID
}

func (g *greeter) Greet(ctx context.Context, req *connectrpc.Request[greetv1.GreetRequest]) (*connectrpc.Response[greetv1.GreetResponse], error) {
	g.seen(ctx)
	switch req.Msg.Name {
	case "fields":
		var v validate.Validator
		v.Check("name", "is not a name")
		v.Check("items[1].sku", validate.Required(""))
		return nil, fmt.Errorf("greet: %w", v.Err())
	case "whoami":
		c, _ := auth.FromContext(ctx)
		return connectrpc.NewResponse(&greetv1.GreetResponse{Greeting: "hi " + c.Subject}), nil
	case "":
		return nil, errs.New(errs.NotFound, "no name")
	case "panic":
		panic("nil map")
	case "secret":
		return nil, errors.New("dsn=postgres://user:secret@db")
	case "slow":
		<-ctx.Done()
		return nil, fmt.Errorf("query: %w", ctx.Err())
	}
	return connectrpc.NewResponse(&greetv1.GreetResponse{Greeting: "hi " + req.Msg.Name}), nil
}

func (g *greeter) Count(ctx context.Context, req *connectrpc.Request[greetv1.GreetRequest], s *connectrpc.ServerStream[greetv1.GreetResponse]) error {
	g.seen(ctx)
	if req.Msg.Name == "" {
		return errs.New(errs.Invalid, "name is required")
	}
	for i := 1; i <= 3; i++ {
		if err := s.Send(&greetv1.GreetResponse{Greeting: fmt.Sprintf("%s %d", req.Msg.Name, i)}); err != nil {
			return err
		}
	}
	return nil
}

func (g *greeter) Chat(ctx context.Context, s *connectrpc.BidiStream[greetv1.GreetRequest, greetv1.GreetResponse]) error {
	g.seen(ctx)
	for {
		req, err := s.Receive()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := s.Send(&greetv1.GreetResponse{Greeting: "echo " + req.Name}); err != nil {
			return err
		}
	}
}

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

type server struct {
	addr   string
	svc    *greeter
	logs   *syncBuffer
	checks *health.Health
}

// start runs the greeter behind NewServer, ServerOptions, health and
// reflection, as a service would.
func start(t *testing.T) server {
	t.Helper()
	buf := &syncBuffer{}
	log, err := logger.New(logger.Options{Writer: buf, Level: "debug"})
	if err != nil {
		t.Fatal(err)
	}
	svc := &greeter{}
	checks := health.New()
	mux := http.NewServeMux()
	mux.Handle(greetv1connect.NewGreetServiceHandler(svc, connectkit.ServerOptions(log, 200*time.Millisecond)))
	connectkit.MountHealthAndReflection(mux, checks, greetv1connect.GreetServiceName)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	// Stands in for tracing middleware (otel.HTTPMiddleware), which stores
	// the trace id for the root module.
	traced := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(logger.WithTraceID(r.Context(), "trace-1")))
	})
	go func() { done <- connectkit.NewServer("", traced).Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return server{addr: ln.Addr().String(), svc: svc, logs: buf, checks: checks}
}

// httpClient is connectkit.NewHTTPClient, closed at the end of the test so
// the server's graceful shutdown does not wait for its idle connection.
func httpClient(t *testing.T) *http.Client {
	c := connectkit.NewHTTPClient()
	t.Cleanup(c.CloseIdleConnections)
	return c
}

func grpcConn(t *testing.T, addr string) *grpc.ClientConn {
	t.Helper()
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// H4 criteria 1, 4 and 5: a grpc-go client calls the connect server
// (unary, server stream, bidi stream); the interceptors run; errs kinds
// arrive as gRPC codes.
func TestGrpcGoClient(t *testing.T) {
	srv := start(t)
	c := greetv1.NewGreetServiceClient(grpcConn(t, srv.addr))
	ctx := metadata.AppendToOutgoingContext(context.Background(), "x-request-id", "r-grpc")

	var header metadata.MD
	res, err := c.Greet(ctx, &greetv1.GreetRequest{Name: "andre"}, grpc.Header(&header))
	if err != nil || res.Greeting != "hi andre" {
		t.Fatalf("unary: %v %v", res, err)
	}
	if got := header.Get("x-request-id"); len(got) != 1 || got[0] != "r-grpc" || srv.svc.last() != "r-grpc" {
		t.Fatalf("request id: header %v, handler %q", got, srv.svc.last())
	}
	if !strings.Contains(srv.logs.String(), `"procedure":"/greet.v1.GreetService/Greet","protocol":"grpc","code":"ok"`) {
		t.Fatalf("no access log line:\n%s", srv.logs)
	}

	_, err = c.Greet(ctx, &greetv1.GreetRequest{})
	if st := status.Convert(err); st.Code() != codes.NotFound || st.Message() != "no name" {
		t.Fatalf("errs.NotFound arrived as %v %q", st.Code(), st.Message())
	}

	stream, err := c.Count(ctx, &greetv1.GreetRequest{Name: "n"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for {
		r, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, r.Greeting)
	}
	if strings.Join(got, ",") != "n 1,n 2,n 3" {
		t.Fatalf("server stream: %v", got)
	}

	bad, err := c.Count(ctx, &greetv1.GreetRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bad.Recv(); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("stream error: %v", err)
	}

	chat, err := c.Chat(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b"} {
		if err := chat.Send(&greetv1.GreetRequest{Name: name}); err != nil {
			t.Fatal(err)
		}
		r, err := chat.Recv()
		if err != nil || r.Greeting != "echo "+name {
			t.Fatalf("bidi: %v %v", r, err)
		}
	}
	if err := chat.CloseSend(); err != nil {
		t.Fatal(err)
	}
	if _, err := chat.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("bidi end: %v", err)
	}
}

// H4 criterion 2: plain HTTP/JSON (the Connect protocol, as curl sends it)
// reaches the same handler; errors come back as JSON with an HTTP status.
func TestHTTPJSON(t *testing.T) {
	srv := start(t)
	post := func(body string) (int, map[string]any) {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
			"http://"+srv.addr+"/greet.v1.GreetService/Greet", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, out
	}
	if code, out := post(`{"name":"andre"}`); code != 200 || out["greeting"] != "hi andre" {
		t.Fatalf("%d %v", code, out)
	}
	if code, out := post(`{}`); code != 404 || out["code"] != "not_found" || out["message"] != "no name" {
		t.Fatalf("%d %v", code, out)
	}
}

// H4 criterion 3: a connect client built with NewHTTPClient calls a grpc-go
// server over the gRPC protocol (cleartext HTTP/2).
func TestConnectClientToGrpcGoServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs := grpc.NewServer()
	greetv1.RegisterGreetServiceServer(gs, grpcGreeter{})
	go func() { _ = gs.Serve(ln) }()
	t.Cleanup(gs.Stop)

	c := greetv1connect.NewGreetServiceClient(httpClient(t), "http://"+ln.Addr().String(),
		connectrpc.WithGRPC(), connectkit.ClientOptions(time.Second))
	ctx := logger.WithRequestID(context.Background(), "r-out")

	res, err := c.Greet(ctx, connectrpc.NewRequest(&greetv1.GreetRequest{Name: "andre"}))
	if err != nil || res.Msg.Greeting != "hi andre (r-out)" {
		t.Fatalf("unary: %v %v", res, err)
	}
	_, err = c.Greet(ctx, connectrpc.NewRequest(&greetv1.GreetRequest{}))
	if errs.KindOf(err) != errs.NotFound || errs.Message(err) != "no name" {
		t.Fatalf("grpc NotFound arrived as %v (kind %v)", err, errs.KindOf(err))
	}

	stream, err := c.Count(ctx, connectrpc.NewRequest(&greetv1.GreetRequest{Name: "n"}))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for stream.Receive() {
		n++
	}
	if stream.Err() != nil || n != 3 {
		t.Fatalf("server stream: n=%d err=%v", n, stream.Err())
	}
}

// grpcGreeter is a grpc-go implementation, for criterion 3.
type grpcGreeter struct {
	greetv1.UnimplementedGreetServiceServer
}

func (grpcGreeter) Greet(ctx context.Context, req *greetv1.GreetRequest) (*greetv1.GreetResponse, error) {
	if req.Name == "" {
		return nil, status.Error(codes.NotFound, "no name")
	}
	md, _ := metadata.FromIncomingContext(ctx)
	return &greetv1.GreetResponse{Greeting: fmt.Sprintf("hi %s (%s)", req.Name, strings.Join(md.Get("x-request-id"), ""))}, nil
}

func (grpcGreeter) Count(req *greetv1.GreetRequest, s grpc.ServerStreamingServer[greetv1.GreetResponse]) error {
	for i := 1; i <= 3; i++ {
		if err := s.Send(&greetv1.GreetResponse{Greeting: fmt.Sprintf("%s %d", req.Name, i)}); err != nil {
			return err
		}
	}
	return nil
}

// H4 criterion 6: standard gRPC tools can use reflection and health.
func TestReflectionAndHealth(t *testing.T) {
	srv := start(t)
	conn := grpcConn(t, srv.addr)
	ctx := context.Background()

	refl, err := reflectionpb.NewServerReflectionClient(conn).ServerReflectionInfo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := refl.Send(&reflectionpb.ServerReflectionRequest{
		MessageRequest: &reflectionpb.ServerReflectionRequest_ListServices{},
	}); err != nil {
		t.Fatal(err)
	}
	r, err := refl.Recv()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range r.GetListServicesResponse().GetService() {
		names = append(names, s.GetName())
	}
	if !strings.Contains(strings.Join(names, ","), greetv1connect.GreetServiceName) {
		t.Fatalf("reflection lists %v", names)
	}
	_ = refl.CloseSend()

	hc := healthpb.NewHealthClient(conn)
	check := func(service string) (healthpb.HealthCheckResponse_ServingStatus, codes.Code) {
		res, err := hc.Check(ctx, &healthpb.HealthCheckRequest{Service: service})
		return res.GetStatus(), status.Code(err)
	}
	if s, c := check(""); s != healthpb.HealthCheckResponse_SERVING || c != codes.OK {
		t.Fatalf("overall: %v %v", s, c)
	}

	srv.checks.Add("postgres", func(context.Context) error { return errors.New("connection refused") })
	srv.checks.Add("redis", func(context.Context) error { return nil })
	for _, tt := range []struct {
		service string
		status  healthpb.HealthCheckResponse_ServingStatus
		code    codes.Code
	}{
		{"", healthpb.HealthCheckResponse_NOT_SERVING, codes.OK},
		{greetv1connect.GreetServiceName, healthpb.HealthCheckResponse_NOT_SERVING, codes.OK},
		{"postgres", healthpb.HealthCheckResponse_NOT_SERVING, codes.OK},
		{"redis", healthpb.HealthCheckResponse_SERVING, codes.OK},
		{"nope", healthpb.HealthCheckResponse_UNKNOWN, codes.NotFound},
	} {
		if s, c := check(tt.service); s != tt.status || c != tt.code {
			t.Errorf("service %q: %v %v, want %v %v", tt.service, s, c, tt.status, tt.code)
		}
	}
}

// gRPC-Web (browsers) reaches the same handler, over HTTP/1.1.
func TestGrpcWeb(t *testing.T) {
	srv := start(t)
	c := greetv1connect.NewGreetServiceClient(&http.Client{}, "http://"+srv.addr, connectrpc.WithGRPCWeb())
	res, err := c.Greet(context.Background(), connectrpc.NewRequest(&greetv1.GreetRequest{Name: "web"}))
	if err != nil || res.Msg.Greeting != "hi web" {
		t.Fatalf("%v %v", res, err)
	}
}

// connect client ↔ connect server: request id goes out and comes back,
// errors keep their kind both ways, panics and internal causes do not leak.
func TestConnectRoundTrip(t *testing.T) {
	srv := start(t)
	c := greetv1connect.NewGreetServiceClient(httpClient(t), "http://"+srv.addr,
		connectrpc.WithGRPC(), connectkit.ClientOptions(5*time.Second))
	ctx := logger.WithRequestID(context.Background(), "r-1")

	res, err := c.Greet(ctx, connectrpc.NewRequest(&greetv1.GreetRequest{Name: "andre"}))
	if err != nil || res.Header().Get(httpx.RequestIDHeader) != "r-1" || srv.svc.last() != "r-1" {
		t.Fatalf("res %v err %v, server saw %q", res, err, srv.svc.last())
	}

	_, err = c.Greet(ctx, connectrpc.NewRequest(&greetv1.GreetRequest{}))
	var ce *connectrpc.Error
	if errs.KindOf(err) != errs.NotFound || !errors.As(err, &ce) || ce.Meta().Get(httpx.RequestIDHeader) != "r-1" ||
		ce.Meta().Get(httpx.TraceIDHeader) != "trace-1" {
		t.Fatalf("not found: %v (kind %v, meta %v)", err, errs.KindOf(err), ce.Meta())
	}

	_, err = c.Greet(ctx, connectrpc.NewRequest(&greetv1.GreetRequest{Name: "secret"}))
	if connectrpc.CodeOf(err) != connectrpc.CodeInternal || strings.Contains(err.Error(), "secret") {
		t.Fatalf("internal error leaked or wrong code: %v", err)
	}

	_, err = c.Greet(ctx, connectrpc.NewRequest(&greetv1.GreetRequest{Name: "panic"}))
	if connectrpc.CodeOf(err) != connectrpc.CodeInternal || strings.Contains(err.Error(), "nil map") {
		t.Fatalf("panic: %v", err)
	}
	logs := srv.logs.String()
	for _, want := range []string{"panic in rpc handler", "nil map", "stack", `"request_id":"r-1"`} {
		if !strings.Contains(logs, want) {
			t.Errorf("log missing %q", want)
		}
	}
	// The server keeps working after a panic.
	if _, err := c.Greet(ctx, connectrpc.NewRequest(&greetv1.GreetRequest{Name: "again"})); err != nil {
		t.Fatalf("after panic: %v", err)
	}

	stream, err := c.Count(ctx, connectrpc.NewRequest(&greetv1.GreetRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	for stream.Receive() {
	}
	if errs.KindOf(stream.Err()) != errs.Invalid || errs.Message(stream.Err()) != "name is required" {
		t.Fatalf("stream error: %v", stream.Err())
	}
	if !errors.As(stream.Err(), &ce) || ce.Meta().Get(httpx.TraceIDHeader) != "trace-1" {
		t.Fatalf("stream error lacks the trace id: %v", stream.Err())
	}
}

func TestServerTimeout(t *testing.T) {
	srv := start(t) // ServerOptions timeout: 200 ms
	c := greetv1connect.NewGreetServiceClient(httpClient(t), "http://"+srv.addr, connectrpc.WithGRPC())
	startAt := time.Now()
	_, err := c.Greet(context.Background(), connectrpc.NewRequest(&greetv1.GreetRequest{Name: "slow"}))
	if connectrpc.CodeOf(err) != connectrpc.CodeDeadlineExceeded || time.Since(startAt) > 5*time.Second {
		t.Fatalf("err %v after %v", err, time.Since(startAt))
	}
	if strings.Contains(err.Error(), "query") {
		t.Fatalf("cause leaked: %v", err)
	}
}

func TestClientTimeout(t *testing.T) {
	srv := start(t)
	c := greetv1connect.NewGreetServiceClient(httpClient(t), "http://"+srv.addr,
		connectrpc.WithGRPC(), connectkit.ClientOptions(30*time.Millisecond))
	_, err := c.Greet(context.Background(), connectrpc.NewRequest(&greetv1.GreetRequest{Name: "slow"}))
	if connectrpc.CodeOf(err) != connectrpc.CodeDeadlineExceeded || errs.KindOf(err) != errs.Unavailable {
		t.Fatalf("err %v (kind %v)", err, errs.KindOf(err))
	}
}

func TestErrorMapping(t *testing.T) {
	tests := []struct {
		err  error
		code connectrpc.Code
		msg  string
		back errs.Kind
	}{
		{errs.New(errs.Invalid, "bad"), connectrpc.CodeInvalidArgument, "bad", errs.Invalid},
		{errs.New(errs.NotFound, "gone"), connectrpc.CodeNotFound, "gone", errs.NotFound},
		{errs.New(errs.Conflict, "dup"), connectrpc.CodeAlreadyExists, "dup", errs.Conflict},
		{errs.New(errs.Unauthorized, "login"), connectrpc.CodeUnauthenticated, "login", errs.Unauthorized},
		{errs.New(errs.Forbidden, "no"), connectrpc.CodePermissionDenied, "no", errs.Forbidden},
		{errs.New(errs.Unavailable, "later"), connectrpc.CodeUnavailable, "later", errs.Unavailable},
		{errs.New(errs.RateLimited, "slow down"), connectrpc.CodeResourceExhausted, "slow down", errs.RateLimited},
		{errs.New(errs.Kind(200), "new kind"), connectrpc.CodeUnknown, "new kind", errs.Internal},
		{fmt.Errorf("repo: %w", errs.New(errs.NotFound, "order 7")), connectrpc.CodeNotFound, "order 7", errs.NotFound},
		{errors.New("dsn=secret"), connectrpc.CodeInternal, "internal error", errs.Internal},
		{fmt.Errorf("q: %w", context.DeadlineExceeded), connectrpc.CodeDeadlineExceeded, "deadline_exceeded", errs.Unavailable},
		{context.Canceled, connectrpc.CodeCanceled, "canceled", errs.Internal},
		{connectrpc.NewError(connectrpc.CodeAborted, errors.New("retry")), connectrpc.CodeAborted, "retry", errs.Conflict},
		{connectrpc.NewError(connectrpc.CodeUnimplemented, errors.New("later")), connectrpc.CodeUnimplemented, "later", errs.Internal},
	}
	for _, tt := range tests {
		t.Run(tt.code.String(), func(t *testing.T) {
			ce := connectkit.ToConnectError(tt.err)
			var got *connectrpc.Error
			if !errors.As(ce, &got) || got.Code() != tt.code || got.Message() != tt.msg {
				t.Fatalf("ToConnectError(%v) = %v, want %v %q", tt.err, ce, tt.code, tt.msg)
			}
			back := connectkit.FromConnectError(ce)
			if errs.KindOf(back) != tt.back || !errors.As(back, &got) {
				t.Fatalf("FromConnectError: kind %v, want %v", errs.KindOf(back), tt.back)
			}
		})
	}
	if connectkit.ToConnectError(nil) != nil || connectkit.FromConnectError(nil) != nil {
		t.Fatal("nil must stay nil")
	}
	plain := errors.New("plain")
	if connectkit.FromConnectError(plain) != plain { //nolint:errorlint // identity
		t.Fatal("non-connect errors must pass through")
	}
}

func Example() {
	log := slog.New(slog.DiscardHandler)
	checks := health.New()

	mux := http.NewServeMux()
	mux.Handle(greetv1connect.NewGreetServiceHandler(&greeter{}, connectkit.ServerOptions(log, 10*time.Second)))
	connectkit.MountHealthAndReflection(mux, checks, greetv1connect.GreetServiceName)
	srv := connectkit.NewServer("127.0.0.1:0", mux) // in a service: a.Add("rpc", srv)

	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	client := greetv1connect.NewGreetServiceClient(connectkit.NewHTTPClient(), "http://"+ln.Addr().String(),
		connectrpc.WithGRPC(), connectkit.ClientOptions(5*time.Second))
	res, err := client.Greet(context.Background(), connectrpc.NewRequest(&greetv1.GreetRequest{Name: "andre"}))
	fmt.Println(res.Msg.GetGreeting(), err)
	_, err = client.Greet(context.Background(), connectrpc.NewRequest(&greetv1.GreetRequest{}))
	fmt.Println(errs.KindOf(err), errs.Message(err))

	stop()
	if err := <-done; err != nil {
		fmt.Println(err)
	}
	// Output:
	// hi andre <nil>
	// not_found no name
}

// Over the Connect protocol (not gRPC) the trace id comes back as an error
// header, and success responses do not carry it.
func TestTraceIDInConnectErrors(t *testing.T) {
	srv := start(t)
	c := greetv1connect.NewGreetServiceClient(httpClient(t), "http://"+srv.addr)
	res, err := c.Greet(t.Context(), connectrpc.NewRequest(&greetv1.GreetRequest{Name: "andre"}))
	if err != nil || res.Header().Get(httpx.TraceIDHeader) != "" {
		t.Fatalf("success: %v, X-Trace-ID %q", err, res.Header().Get(httpx.TraceIDHeader))
	}
	_, err = c.Greet(t.Context(), connectrpc.NewRequest(&greetv1.GreetRequest{}))
	var ce *connectrpc.Error
	if !errors.As(err, &ce) || ce.Code() != connectrpc.CodeNotFound || ce.Meta().Get(httpx.TraceIDHeader) != "trace-1" {
		t.Fatalf("got %v, meta %v; want not_found with X-Trace-ID trace-1", err, ce.Meta())
	}
}

// Behind httpx.RequestID the handler uses the middleware's id, and the
// response carries one X-Request-ID, not two.
func TestRequestIDBehindHTTPMiddleware(t *testing.T) {
	buf := &syncBuffer{}
	log, err := logger.New(logger.Options{Writer: buf})
	if err != nil {
		t.Fatal(err)
	}
	svc := &greeter{}
	mux := http.NewServeMux()
	mux.Handle(greetv1connect.NewGreetServiceHandler(svc, connectkit.ServerOptions(log, time.Second)))
	ts := httptest.NewServer(httpx.Chain(mux, httpx.RequestID()))
	t.Cleanup(ts.Close)

	for _, body := range []string{`{"name":"andre"}`, `{}`} { // success, not_found
		res, err := http.Post(ts.URL+"/"+greetv1connect.GreetServiceName+"/Greet", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		ids := res.Header.Values(httpx.RequestIDHeader)
		if len(ids) != 1 || ids[0] != svc.last() {
			t.Errorf("%s: status %d, X-Request-ID %v, handler saw %q; want one id, the handler's", body, res.StatusCode, ids, svc.last())
		}
	}
}
