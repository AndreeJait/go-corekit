package connect

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	connectrpc "connectrpc.com/connect"

	"github.com/AndreeJait/go-corekit/auth"
	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/ratelimit"
)

// guard runs check before every handled call, unary or stream. The context
// it returns goes to the handler; an error stops the call.
func guard(check func(ctx context.Context, h http.Header, peer connectrpc.Peer) (context.Context, error)) connectrpc.Interceptor {
	return interceptor{
		unary: func(next connectrpc.UnaryFunc) connectrpc.UnaryFunc {
			return func(ctx context.Context, req connectrpc.AnyRequest) (connectrpc.AnyResponse, error) {
				if req.Spec().IsClient {
					return next(ctx, req)
				}
				ctx, err := check(ctx, req.Header(), req.Peer())
				if err != nil {
					return nil, err
				}
				return next(ctx, req)
			}
		},
		streamingServer: func(next connectrpc.StreamingHandlerFunc) connectrpc.StreamingHandlerFunc {
			return func(ctx context.Context, conn connectrpc.StreamingHandlerConn) error {
				ctx, err := check(ctx, conn.RequestHeader(), conn.Peer())
				if err != nil {
					return err
				}
				return next(ctx, conn)
			}
		},
	}
}

// Authenticate lets only calls with a good bearer token in the
// "authorization" metadata through and puts its claims in the context
// ([auth.FromContext]), like httpx.Authenticate. Others get
// unauthenticated. Add it after [ServerOptions], so its errors are logged
// and mapped:
//
//	greetv1connect.NewGreetServiceHandler(svc,
//		connectkit.ServerOptions(log, timeout),
//		connect.WithInterceptors(connectkit.Authenticate(verifier)))
func Authenticate(v auth.Verifier) connectrpc.Interceptor {
	return guard(func(ctx context.Context, h http.Header, _ connectrpc.Peer) (context.Context, error) {
		token, ok := auth.BearerToken(h.Get("Authorization"))
		if !ok {
			return nil, errs.New(errs.Unauthorized, "missing bearer token")
		}
		claims, err := v.Verify(ctx, token)
		if err != nil {
			return nil, err
		}
		return auth.WithClaims(ctx, claims), nil
	})
}

// RateLimitKey returns what a call is counted by; "" means the call is not
// limited.
type RateLimitKey func(ctx context.Context, header http.Header, peer connectrpc.Peer) string

// ByPeer counts by the IP address of the connection (the /64 network for
// IPv6). Behind a proxy that is the address of the proxy: count by user
// there, or put httpx.RateLimit with httpx.ClientIP in front of the handler.
func ByPeer(_ context.Context, _ http.Header, peer connectrpc.Peer) string {
	host, _, err := net.SplitHostPort(peer.Addr)
	if err != nil {
		return peer.Addr
	}
	if ip, err := netip.ParseAddr(host); err == nil && ip.Unmap().Is6() {
		if p, err := ip.WithZone("").Prefix(64); err == nil {
			return p.String()
		}
	}
	return host
}

// BySubject counts by the caller's token subject. Put it after
// [Authenticate]. Calls without claims are not limited.
func BySubject(ctx context.Context, _ http.Header, _ connectrpc.Peer) string {
	c, _ := auth.FromContext(ctx)
	return c.Subject
}

// RateLimit refuses calls over the limit of l with resource_exhausted and a
// Retry-After (seconds) in the error metadata, like httpx.RateLimit. A
// stream counts as one call. If the limiter itself fails, the call goes
// through and the failure is logged with slog.Default(). Add it after
// [ServerOptions], like [Authenticate].
func RateLimit(l ratelimit.Limiter, key RateLimitKey) connectrpc.Interceptor {
	return guard(func(ctx context.Context, h http.Header, peer connectrpc.Peer) (context.Context, error) {
		k := key(ctx, h, peer)
		if k == "" {
			return ctx, nil
		}
		res, err := l.Allow(ctx, k)
		if err != nil {
			slog.Default().ErrorContext(ctx, "rate limiter failed", "err", err, "fail_closed", false)
			return ctx, nil
		}
		if !res.Allowed {
			ce := connectrpc.NewError(connectrpc.CodeResourceExhausted, errors.New("too many requests"))
			ce.Meta().Set("Retry-After", retryAfter(res.RetryAfter))
			return nil, ce
		}
		return ctx, nil
	})
}

func retryAfter(d time.Duration) string { return strconv.Itoa(int(math.Ceil(d.Seconds()))) }
