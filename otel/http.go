package otel

import (
	"net/http"
	"strings"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/trace"

	"github.com/AndreeJait/go-corekit/httpx"
	"github.com/AndreeJait/go-corekit/logger"
)

// HTTPMiddleware traces each request and records the standard HTTP server
// metrics, with otelhttp. A trace started by the caller (traceparent header)
// is continued. Put it first in the chain, so the span covers the other
// middleware:
//
//	h := httpx.Chain(mux, otelkit.HTTPMiddleware(), httpx.RequestID(), httpx.AccessLog(log), ...)
//
// It works the same around Gin and Echo engines. Behind an http.ServeMux,
// spans are named after the method and the matched route
// ("GET /orders/{id}") and metrics carry http.route; elsewhere (Gin, Echo,
// no route matched) spans are named after the method only ("GET"). Pass
// otelhttp options to change that.
//
// Middleware that copies the request (RequestID, Timeout, anything calling
// r.WithContext) hides the route the mux sets on its copy. Wrap each mux
// in [Route] so the route still reaches the span and the metrics.
//
// It also stores the trace id with [logger.WithTraceID], so error responses
// carry it: [httpx.WriteError] puts it in the body and the X-Trace-ID
// header, and the rpc/connect RequestID interceptor in Connect error
// metadata. Connect handlers mounted behind this middleware get it too.
func HTTPMiddleware(opts ...otelhttp.Option) httpx.Middleware {
	return func(next http.Handler) http.Handler {
		return otelhttp.NewHandler(withTraceID(next), "http.server", append([]otelhttp.Option{
			otelhttp.WithSpanNameFormatter(spanName),
			otelhttp.WithRouteTracking(),
		}, opts...)...)
	}
}

// Route records the route matched by mux on the span and metrics of the
// enclosing [HTTPMiddleware], even when the middleware between them copies
// the request. Wrap every ServeMux, directly, as the innermost handler;
// with nested muxes the innermost matched route wins:
//
//	rest := http.NewServeMux() // "GET /v1/orders/{id}", ...
//	mux := http.NewServeMux()
//	mux.Handle("/v1/", httpx.Chain(otelkit.Route(rest), httpx.Timeout(5*time.Second)))
//	h := httpx.Chain(otelkit.Route(mux), otelkit.HTTPMiddleware(), httpx.RequestID(), ...)
//
// Without Route, the API above records no http.route at all: RequestID
// passes a copy of the request to the mux.
func Route(mux http.Handler) http.Handler { return otelhttp.RouteMiddleware(mux) }

// spanName is "METHOD route" once the mux has set r.Pattern, as the
// OpenTelemetry HTTP conventions name server spans, and "METHOD" before
// that. otelhttp calls it when the span starts and again after the handler.
func spanName(_ string, r *http.Request) string {
	if route := route(r.Pattern); route != "" {
		return r.Method + " " + route
	}
	return r.Method
}

// route strips the method and host from a ServeMux pattern:
// "GET example.com/orders/{id}" gives "/orders/{id}".
func route(pattern string) string {
	if i := strings.IndexByte(pattern, ' '); i >= 0 {
		pattern = pattern[i+1:]
	}
	if i := strings.IndexByte(pattern, '/'); i >= 0 {
		return pattern[i:]
	}
	return ""
}

// withTraceID copies the trace id of the request's span into the context
// the root module reads ([logger.TraceID]).
func withTraceID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sc := trace.SpanContextFromContext(r.Context()); sc.HasTraceID() {
			rc := r.WithContext(logger.WithTraceID(r.Context(), sc.TraceID().String()))
			next.ServeHTTP(w, rc)
			// The mux sets Pattern on the request it got; otelhttp reads it
			// from its own, for the span name and the http.route label.
			r.Pattern = rc.Pattern
			return
		}
		next.ServeHTTP(w, r)
	})
}

// HTTPTransport wraps base (nil means http.DefaultTransport) so each call
// gets a client span and sends the trace context (traceparent header):
//
//	client := httpclient.New(httpclient.Options{})
//	client.Transport = otelkit.HTTPTransport(client.Transport)
//
// Wrapped this way, one span covers a call and its retries.
func HTTPTransport(base http.RoundTripper, opts ...otelhttp.Option) http.RoundTripper {
	return otelhttp.NewTransport(base, opts...)
}
