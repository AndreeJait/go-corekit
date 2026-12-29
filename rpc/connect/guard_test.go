package connect_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	connectrpc "connectrpc.com/connect"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/AndreeJait/go-corekit/auth"
	"github.com/AndreeJait/go-corekit/errs"
	connectkit "github.com/AndreeJait/go-corekit/rpc/connect"
	greetv1 "github.com/AndreeJait/go-corekit/rpc/connect/internal/testpb/greet/v1"
	"github.com/AndreeJait/go-corekit/rpc/connect/internal/testpb/greet/v1/greetv1connect"

	"github.com/AndreeJait/go-corekit/ratelimit"
	"github.com/AndreeJait/go-corekit/ratelimit/memory"
)

var wantFields = []errs.Field{{Name: "name", Message: "is not a name"}, {Name: "items[1].sku", Message: "is required"}}

// Wrong input fields reach a Connect client as errs.Fields and a grpc-go
// client as the standard google.rpc.BadRequest detail.
func TestFieldDetails(t *testing.T) {
	srv := start(t)
	c := greetv1connect.NewGreetServiceClient(httpClient(t), "http://"+srv.addr, connectkit.ClientOptions(0))
	_, err := c.Greet(t.Context(), connectrpc.NewRequest(&greetv1.GreetRequest{Name: "fields"}))
	if errs.KindOf(err) != errs.Invalid || !slices.Equal(errs.Fields(err), wantFields) {
		t.Fatalf("connect: %v %v", err, errs.Fields(err))
	}
	_, err = greetv1.NewGreetServiceClient(grpcConn(t, srv.addr)).Greet(t.Context(), &greetv1.GreetRequest{Name: "fields"})
	st := status.Convert(err)
	if st.Code() != codes.InvalidArgument || len(st.Details()) != 1 {
		t.Fatalf("grpc: %v %v", err, st.Details())
	}
	br, ok := st.Details()[0].(*errdetails.BadRequest)
	if !ok || len(br.FieldViolations) != 2 || br.FieldViolations[1].Field != "items[1].sku" || br.FieldViolations[1].Description != "is required" {
		t.Fatalf("grpc detail: %v", st.Details())
	}
}

type verifier struct{}

func (verifier) Verify(_ context.Context, token string) (auth.Claims, error) {
	if !strings.HasPrefix(token, "good-") {
		return auth.Claims{}, errs.New(errs.Unauthorized, "token is not valid")
	}
	return auth.Claims{Subject: strings.TrimPrefix(token, "good-")}, nil
}

func guarded(t *testing.T, is ...connectrpc.Interceptor) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle(greetv1connect.NewGreetServiceHandler(&greeter{},
		connectkit.ServerOptions(slog.New(slog.DiscardHandler), time.Second), connectrpc.WithInterceptors(is...)))
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.Protocols = new(http.Protocols)
	srv.Config.Protocols.SetHTTP1(true)
	srv.Config.Protocols.SetUnencryptedHTTP2(true)
	srv.Start()
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

func bearer(ctx context.Context, token string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
}

func TestAuthenticate(t *testing.T) {
	c := greetv1.NewGreetServiceClient(grpcConn(t, guarded(t, connectkit.Authenticate(verifier{}))))
	req := &greetv1.GreetRequest{Name: "whoami"}
	resp, err := c.Greet(bearer(t.Context(), "good-ann"), req)
	if err != nil || resp.Greeting != "hi ann" {
		t.Fatalf("%v %v", resp, err)
	}
	for name, ctx := range map[string]context.Context{"none": t.Context(), "bad": bearer(t.Context(), "bad")} {
		if _, err := c.Greet(ctx, req); status.Code(err) != codes.Unauthenticated {
			t.Errorf("%s token: %v", name, err)
		}
		s, err := c.Count(ctx, req)
		if err == nil {
			_, err = s.Recv()
		}
		if status.Code(err) != codes.Unauthenticated {
			t.Errorf("%s token, stream: %v", name, err)
		}
	}
}

func TestRateLimit(t *testing.T) {
	addr := guarded(t, connectkit.Authenticate(verifier{}),
		connectkit.RateLimit(memory.New(ratelimit.PerMinute(1)), connectkit.BySubject))
	c := greetv1.NewGreetServiceClient(grpcConn(t, addr))
	req := &greetv1.GreetRequest{Name: "whoami"}
	if _, err := c.Greet(bearer(t.Context(), "good-ann"), req); err != nil {
		t.Fatal(err)
	}
	var trailer metadata.MD
	_, err := c.Greet(bearer(t.Context(), "good-ann"), req, grpc.Trailer(&trailer))
	if status.Code(err) != codes.ResourceExhausted || !slices.Equal(trailer.Get("retry-after"), []string{"60"}) {
		t.Fatalf("%v, trailer %v", err, trailer)
	}
	if _, err := c.Greet(bearer(t.Context(), "good-bob"), req); err != nil {
		t.Fatalf("another caller is limited too: %v", err)
	}
	cc := greetv1connect.NewGreetServiceClient(httpClient(t), "http://"+addr, connectkit.ClientOptions(0))
	r := connectrpc.NewRequest(req)
	r.Header().Set("Authorization", "Bearer good-ann")
	if _, err := cc.Greet(t.Context(), r); errs.KindOf(err) != errs.RateLimited {
		t.Fatalf("connect client: %v", err)
	}
}

type brokenLimiter struct{}

func (brokenLimiter) Allow(context.Context, string) (ratelimit.Result, error) {
	return ratelimit.Result{}, errors.New("redis down")
}

func TestRateLimiterFailureLetsCallsThrough(t *testing.T) {
	c := greetv1.NewGreetServiceClient(grpcConn(t, guarded(t, connectkit.RateLimit(brokenLimiter{}, connectkit.ByPeer))))
	if _, err := c.Greet(t.Context(), &greetv1.GreetRequest{Name: "ann"}); err != nil {
		t.Fatal(err)
	}
}

func TestByPeer(t *testing.T) {
	for addr, want := range map[string]string{
		"203.0.113.7:12": "203.0.113.7", "[2001:db8:1:2:3::4]:5": "2001:db8:1:2::/64", "pipe": "pipe",
	} {
		if got := connectkit.ByPeer(t.Context(), nil, connectrpc.Peer{Addr: addr}); got != want {
			t.Errorf("%s: %q, want %q", addr, got, want)
		}
	}
}
