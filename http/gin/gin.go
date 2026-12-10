// Package gin runs a Gin engine with the go-corekit HTTP conventions: the
// [httpx] middleware (request id, access log, panic recovery, timeout)
// around the engine, and errors written from [errs] kinds as the same JSON
// body as plain net/http.
//
// The package has the same name as Gin; import it under another name:
//
//	import ginkit "github.com/AndreeJait/go-corekit/http/gin"
//
//	e := ginkit.New()
//	e.POST("/orders", ginkit.Handle(createOrder))
//	a.Add("http", ginkit.NewServer(":8080", e,
//		httpx.RequestID(), httpx.AccessLog(log), httpx.Recover(log), httpx.Timeout(10*time.Second)))
package gin

import (
	"context"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/httpx"
)

// New returns a Gin engine set up to run behind the httpx middleware:
//
//   - no Gin logger and no Gin recovery: httpx.AccessLog and httpx.Recover
//     do that, the same way for every framework;
//   - ContextWithFallback is on, so a *gin.Context used as a
//     context.Context sees the request context (request id, deadline);
//   - unknown routes answer 404 with the errs JSON body.
//
// Gin's mode (debug or release) is global: call gin.SetMode yourself.
func New() *gin.Engine {
	e := gin.New()
	e.ContextWithFallback = true
	e.NoRoute(func(c *gin.Context) {
		WriteError(c, errs.New(errs.NotFound, "route not found"))
	})
	return e
}

// NewServer returns an [httpx.Server] (an app component) serving e wrapped
// in mws. The first middleware is the outermost; the recommended order is
// httpx.RequestID, AccessLog, Recover, Timeout.
func NewServer(addr string, e *gin.Engine, mws ...httpx.Middleware) *httpx.Server {
	return httpx.NewServer(addr, httpx.Chain(e, mws...))
}

// HandlerFunc is a Gin handler that returns an error.
type HandlerFunc func(c *gin.Context) error

// Handle adapts fn to a gin.HandlerFunc that writes a returned error with
// [WriteError].
func Handle(fn HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := fn(c); err != nil {
			WriteError(c, err)
		}
	}
}

// WriteError writes err like [httpx.WriteError] (status from its errs kind,
// JSON body) and aborts the handler chain. If the response was already
// started, it only logs err with slog.Default().
func WriteError(c *gin.Context, err error) {
	c.Abort()
	if c.Writer.Written() {
		slog.Default().ErrorContext(c.Request.Context(), "error after response started", "err", err)
		return
	}
	httpx.WriteError(c.Writer, c.Request, err)
}

// DecodeJSON is [httpx.DecodeJSON] on the request: one JSON value of at
// most 1 MiB, every failure an errs.Invalid with a client-safe message.
func DecodeJSON(c *gin.Context, dst any) error {
	return httpx.DecodeJSON(c.Request, dst)
}

// Timeout gives the request context of the routes it is used on a deadline
// d, like [httpx.Timeout] does for the whole server. Use it on a route
// group that needs a different limit.
func Timeout(d time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), d)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}
