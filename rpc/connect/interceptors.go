package connect

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	connectrpc "connectrpc.com/connect"

	"github.com/AndreeJait/go-corekit/httpx"
	"github.com/AndreeJait/go-corekit/logger"
)

// ServerOptions is the recommended interceptor set for handlers, outermost
// first: [RequestID], [Log], [Recover], [Timeout] (skipped if timeout <= 0)
// and [Errors]. Pass it to a generated New...Handler.
func ServerOptions(log *slog.Logger, timeout time.Duration) connectrpc.HandlerOption {
	is := []connectrpc.Interceptor{RequestID(), Log(log), Recover(log)}
	if timeout > 0 {
		is = append(is, Timeout(timeout))
	}
	return connectrpc.WithInterceptors(append(is, Errors())...)
}

// ClientOptions is the recommended interceptor set for clients: [RequestID]
// (sends the context's request id) and [Errors] (returns errs kinds), plus
// [Timeout] for unary calls if timeout > 0. Pass it to a generated
// New...Client.
func ClientOptions(timeout time.Duration) connectrpc.ClientOption {
	is := []connectrpc.Interceptor{RequestID()}
	if timeout > 0 {
		is = append(is, Timeout(timeout))
	}
	return connectrpc.WithInterceptors(append(is, Errors())...)
}

// interceptor builds a connect.Interceptor from three optional funcs; a nil
// func passes the call through.
type interceptor struct {
	unary           func(connectrpc.UnaryFunc) connectrpc.UnaryFunc
	streamingClient func(connectrpc.StreamingClientFunc) connectrpc.StreamingClientFunc
	streamingServer func(connectrpc.StreamingHandlerFunc) connectrpc.StreamingHandlerFunc
}

func (i interceptor) WrapUnary(next connectrpc.UnaryFunc) connectrpc.UnaryFunc {
	if i.unary == nil {
		return next
	}
	return i.unary(next)
}

func (i interceptor) WrapStreamingClient(next connectrpc.StreamingClientFunc) connectrpc.StreamingClientFunc {
	if i.streamingClient == nil {
		return next
	}
	return i.streamingClient(next)
}

func (i interceptor) WrapStreamingHandler(next connectrpc.StreamingHandlerFunc) connectrpc.StreamingHandlerFunc {
	if i.streamingServer == nil {
		return next
	}
	return i.streamingServer(next)
}

// RequestID passes the request id along, like [httpx.RequestID] does for
// HTTP, using the X-Request-ID header (gRPC metadata x-request-id).
//
// In handlers it takes the id from the request, or makes a new one if it
// is missing or unsafe, puts it in the context (log records include it)
// and sends it back in the response header (or the error metadata). If
// [httpx.RequestID] runs in front of the handler, its id is used and sent
// once, by the middleware. Errors
// also get the context's trace id ([logger.TraceID], stored by tracing
// middleware) in the X-Trace-ID metadata, so a client can report one id
// that opens the trace. In clients it sends the id of the context, if the
// request has none.
func RequestID() connectrpc.Interceptor {
	return interceptor{
		unary: func(next connectrpc.UnaryFunc) connectrpc.UnaryFunc {
			return func(ctx context.Context, req connectrpc.AnyRequest) (connectrpc.AnyResponse, error) {
				if req.Spec().IsClient {
					setOutgoingID(ctx, req.Header())
					return next(ctx, req)
				}
				id, outer := incomingID(ctx, req.Header())
				resp, err := next(logger.WithRequestID(ctx, id), req)
				if resp != nil && !outer {
					resp.Header().Set(httpx.RequestIDHeader, id)
				}
				var ce *connectrpc.Error
				if errors.As(err, &ce) {
					if !outer {
						ce.Meta().Set(httpx.RequestIDHeader, id)
					}
					if tid := logger.TraceID(ctx); tid != "" {
						ce.Meta().Set(httpx.TraceIDHeader, tid)
					}
				}
				return resp, err
			}
		},
		streamingClient: func(next connectrpc.StreamingClientFunc) connectrpc.StreamingClientFunc {
			return func(ctx context.Context, spec connectrpc.Spec) connectrpc.StreamingClientConn {
				conn := next(ctx, spec)
				setOutgoingID(ctx, conn.RequestHeader())
				return conn
			}
		},
		streamingServer: func(next connectrpc.StreamingHandlerFunc) connectrpc.StreamingHandlerFunc {
			return func(ctx context.Context, conn connectrpc.StreamingHandlerConn) error {
				id, outer := incomingID(ctx, conn.RequestHeader())
				if !outer {
					conn.ResponseHeader().Set(httpx.RequestIDHeader, id)
				}
				err := next(logger.WithRequestID(ctx, id), conn)
				var ce *connectrpc.Error
				if tid := logger.TraceID(ctx); tid != "" && errors.As(err, &ce) {
					ce.Meta().Set(httpx.TraceIDHeader, tid)
				}
				return err
			}
		},
	}
}

// incomingID returns the request id for a handler. If HTTP middleware
// ([httpx.RequestID]) already chose one, it is in ctx and on the response,
// so outer is true and the interceptor must not send a second one.
// Otherwise it is the client's header or a new id.
func incomingID(ctx context.Context, h http.Header) (id string, outer bool) {
	if id := logger.RequestID(ctx); id != "" {
		return id, true
	}
	if id := h.Get(httpx.RequestIDHeader); httpx.ValidRequestID(id) {
		return id, false
	}
	return httpx.NewRequestID(), false
}

func setOutgoingID(ctx context.Context, h http.Header) {
	if id := logger.RequestID(ctx); id != "" && h.Get(httpx.RequestIDHeader) == "" {
		h.Set(httpx.RequestIDHeader, id)
	}
}

// Log logs one line per handled call, like [httpx.AccessLog]: procedure,
// protocol, code and duration, plus the context fields (request id).
// Server faults (internal, unknown, data_loss, unavailable,
// deadline_exceeded, unimplemented) are logged at error level, other
// errors at warn, success at info. Clients are not logged.
func Log(log *slog.Logger) connectrpc.Interceptor {
	record := func(ctx context.Context, spec connectrpc.Spec, protocol string, start time.Time, err error) {
		level, code := slog.LevelInfo, "ok"
		if err != nil {
			c := connectrpc.CodeOf(err)
			code = c.String()
			level = slog.LevelWarn
			if serverFault(c) {
				level = slog.LevelError
			}
		}
		log.LogAttrs(ctx, level, "rpc request",
			slog.String("procedure", spec.Procedure),
			slog.String("protocol", protocol),
			slog.String("code", code),
			slog.Duration("duration", time.Since(start)),
		)
	}
	return interceptor{
		unary: func(next connectrpc.UnaryFunc) connectrpc.UnaryFunc {
			return func(ctx context.Context, req connectrpc.AnyRequest) (connectrpc.AnyResponse, error) {
				if req.Spec().IsClient {
					return next(ctx, req)
				}
				start := time.Now()
				resp, err := next(ctx, req)
				record(ctx, req.Spec(), req.Peer().Protocol, start, err)
				return resp, err
			}
		},
		streamingServer: func(next connectrpc.StreamingHandlerFunc) connectrpc.StreamingHandlerFunc {
			return func(ctx context.Context, conn connectrpc.StreamingHandlerConn) error {
				start := time.Now()
				err := next(ctx, conn)
				record(ctx, conn.Spec(), conn.Peer().Protocol, start, err)
				return err
			}
		},
	}
}

func serverFault(c connectrpc.Code) bool {
	switch c {
	case connectrpc.CodeInternal, connectrpc.CodeUnknown, connectrpc.CodeDataLoss,
		connectrpc.CodeUnavailable, connectrpc.CodeDeadlineExceeded, connectrpc.CodeUnimplemented:
		return true
	}
	return false
}

// Recover turns a panic in a handler into an internal error for the
// client and an error log with the stack, like [httpx.Recover].
// http.ErrAbortHandler is passed on.
func Recover(log *slog.Logger) connectrpc.Interceptor {
	recovered := func(ctx context.Context, spec connectrpc.Spec, v any) error {
		if v == http.ErrAbortHandler { //nolint:errorlint // sentinel compared as net/http does
			panic(v)
		}
		log.ErrorContext(ctx, "panic in rpc handler",
			"procedure", spec.Procedure, "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
		return connectrpc.NewError(connectrpc.CodeInternal, errors.New("internal error"))
	}
	return interceptor{
		unary: func(next connectrpc.UnaryFunc) connectrpc.UnaryFunc {
			return func(ctx context.Context, req connectrpc.AnyRequest) (resp connectrpc.AnyResponse, err error) {
				if req.Spec().IsClient {
					return next(ctx, req)
				}
				defer func() {
					if v := recover(); v != nil {
						resp, err = nil, recovered(ctx, req.Spec(), v)
					}
				}()
				return next(ctx, req)
			}
		},
		streamingServer: func(next connectrpc.StreamingHandlerFunc) connectrpc.StreamingHandlerFunc {
			return func(ctx context.Context, conn connectrpc.StreamingHandlerConn) (err error) {
				defer func() {
					if v := recover(); v != nil {
						err = recovered(ctx, conn.Spec(), v)
					}
				}()
				return next(ctx, conn)
			}
		},
	}
}

// Timeout gives each call a deadline d, like [httpx.Timeout]; an earlier
// deadline already in the context wins. In handlers it limits unary and
// streaming calls; in clients, unary calls only (a stream outlives the
// call that opens it, so give streams a deadline with their context).
// gRPC and Connect send the deadline to the server.
func Timeout(d time.Duration) connectrpc.Interceptor {
	return interceptor{
		unary: func(next connectrpc.UnaryFunc) connectrpc.UnaryFunc {
			return func(ctx context.Context, req connectrpc.AnyRequest) (connectrpc.AnyResponse, error) {
				ctx, cancel := context.WithTimeout(ctx, d)
				defer cancel()
				return next(ctx, req)
			}
		},
		streamingServer: func(next connectrpc.StreamingHandlerFunc) connectrpc.StreamingHandlerFunc {
			return func(ctx context.Context, conn connectrpc.StreamingHandlerConn) error {
				ctx, cancel := context.WithTimeout(ctx, d)
				defer cancel()
				return next(ctx, conn)
			}
		},
	}
}

// Errors maps errors between [errs] kinds and RPC codes. In handlers it
// applies [ToConnectError] to returned errors (internal causes are logged
// with slog.Default(), never sent). In clients it applies
// [FromConnectError], so callers get errs kinds and errors.As still finds
// the *connect.Error.
func Errors() connectrpc.Interceptor {
	toClient := func(ctx context.Context, procedure string, err error) error {
		if err == nil {
			return nil
		}
		ce := ToConnectError(err)
		if connectrpc.CodeOf(ce) == connectrpc.CodeInternal && ce != err { //nolint:errorlint // identity check: was it converted?
			slog.Default().ErrorContext(ctx, "rpc failed", "procedure", procedure, "err", err)
		}
		return ce
	}
	return interceptor{
		unary: func(next connectrpc.UnaryFunc) connectrpc.UnaryFunc {
			return func(ctx context.Context, req connectrpc.AnyRequest) (connectrpc.AnyResponse, error) {
				resp, err := next(ctx, req)
				if req.Spec().IsClient {
					return resp, FromConnectError(err)
				}
				return resp, toClient(ctx, req.Spec().Procedure, err)
			}
		},
		streamingClient: func(next connectrpc.StreamingClientFunc) connectrpc.StreamingClientFunc {
			return func(ctx context.Context, spec connectrpc.Spec) connectrpc.StreamingClientConn {
				return errorsClientConn{next(ctx, spec)}
			}
		},
		streamingServer: func(next connectrpc.StreamingHandlerFunc) connectrpc.StreamingHandlerFunc {
			return func(ctx context.Context, conn connectrpc.StreamingHandlerConn) error {
				return toClient(ctx, conn.Spec().Procedure, next(ctx, conn))
			}
		},
	}
}

// errorsClientConn maps the errors a client stream returns. io.EOF, which
// streams use to say "done", is not a *connect.Error and passes unchanged.
type errorsClientConn struct {
	connectrpc.StreamingClientConn
}

func (c errorsClientConn) Send(msg any) error {
	return FromConnectError(c.StreamingClientConn.Send(msg))
}

func (c errorsClientConn) Receive(msg any) error {
	return FromConnectError(c.StreamingClientConn.Receive(msg))
}

func (c errorsClientConn) CloseRequest() error {
	return FromConnectError(c.StreamingClientConn.CloseRequest())
}

func (c errorsClientConn) CloseResponse() error {
	return FromConnectError(c.StreamingClientConn.CloseResponse())
}
