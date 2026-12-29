// Package echo runs an Echo (v5) server with the go-corekit HTTP
// conventions: the [httpx] middleware (request id, access log, panic
// recovery, timeout) around the server, and errors written from [errs]
// kinds as the same JSON body as plain net/http.
//
// The package has the same name as Echo; import it under another name:
//
//	import echokit "github.com/AndreeJait/go-corekit/http/echo"
//
//	e := echokit.New()
//	e.POST("/orders", createOrder) // func(c *echo.Context) error
//	a.Add("http", echokit.NewServer(":8080", e,
//		httpx.RequestID(), httpx.AccessLog(log), httpx.Recover(log), httpx.Timeout(10*time.Second)))
package echo

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/httpx"
)

// New returns an Echo server set up to run behind the httpx middleware:
// errors returned by handlers are written by [ErrorHandler], and Echo logs
// with slog.Default(). Add no Echo logger or recover middleware:
// httpx.AccessLog and httpx.Recover do that, the same way for every
// framework.
func New() *echo.Echo {
	e := echo.New()
	e.HTTPErrorHandler = ErrorHandler
	e.Logger = slog.Default()
	return e
}

// NewServer returns an [httpx.Server] (an app component) serving e wrapped
// in mws. The first middleware is the outermost; the recommended order is
// httpx.RequestID, AccessLog, Recover, Timeout.
func NewServer(addr string, e *echo.Echo, mws ...httpx.Middleware) *httpx.Server {
	return httpx.NewServer(addr, httpx.Chain(e, mws...))
}

// ErrorHandler writes errors returned by handlers:
//
//   - errors with an errs kind, and plain errors, exactly like
//     [httpx.WriteError] (internal errors get a generic message);
//   - Echo's own errors (unknown route, method not allowed, body too
//     large, bind errors…) with their status, in the same JSON body.
//
// If the response was already started, it only logs the error.
func ErrorHandler(c *echo.Context, err error) {
	if r, _ := echo.UnwrapResponse(c.Response()); r != nil && r.Committed {
		slog.Default().ErrorContext(c.Request().Context(), "error after response started", "err", err)
		return
	}
	var kinded *errs.Error
	var coder echo.HTTPStatusCoder
	if errors.As(err, &kinded) || !errors.As(err, &coder) || coder.StatusCode() == 0 {
		httpx.WriteError(c.Response(), c.Request(), err)
		return
	}
	status := coder.StatusCode()
	if kind, ok := statusKind[status]; ok {
		httpx.WriteError(c.Response(), c.Request(), errs.Wrap(err, kind, message(err, status)))
		return
	}
	httpx.WriteJSON(c.Response(), status, httpx.ErrorBody{Error: httpx.ErrorDetail{
		Code:      code(status),
		Message:   message(err, status),
		RequestID: c.Response().Header().Get(httpx.RequestIDHeader),
	}})
}

// statusKind maps Echo error statuses that have an errs kind.
var statusKind = map[int]errs.Kind{
	http.StatusBadRequest:          errs.Invalid,
	http.StatusUnauthorized:        errs.Unauthorized,
	http.StatusForbidden:           errs.Forbidden,
	http.StatusNotFound:            errs.NotFound,
	http.StatusConflict:            errs.Conflict,
	http.StatusTooManyRequests:     errs.RateLimited,
	http.StatusInternalServerError: errs.Internal,
	http.StatusServiceUnavailable:  errs.Unavailable,
}

// message is the client-safe text of an Echo error.
func message(err error, status int) string {
	if errors.Is(err, echo.ErrNotFound) {
		return "route not found"
	}
	var he *echo.HTTPError
	if errors.As(err, &he) && he.Message != "" {
		return he.Message
	}
	return strings.ToLower(http.StatusText(status))
}

// code turns a status without an errs kind into a code such as
// "method_not_allowed" or "request_entity_too_large".
func code(status int) string {
	text := http.StatusText(status)
	if text == "" {
		return "error"
	}
	return strings.ReplaceAll(strings.ToLower(text), " ", "_")
}

// DecodeJSON is [httpx.DecodeJSON] on the request: one JSON value of at
// most 1 MiB, every failure an errs.Invalid with a client-safe message.
// Echo's c.Bind also works; its errors are written with status 400.
func DecodeJSON(c *echo.Context, dst any) error {
	return httpx.DecodeJSON(c.Request(), dst)
}

// Timeout gives the request context of the routes it is used on a deadline
// d, like [httpx.Timeout] does for the whole server. Use it on a route
// group that needs a different limit.
func Timeout(d time.Duration) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			ctx, cancel := context.WithTimeout(c.Request().Context(), d)
			defer cancel()
			c.SetRequest(c.Request().WithContext(ctx))
			return next(c)
		}
	}
}
