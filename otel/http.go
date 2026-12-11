package otel

import (
	"net/http"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/AndreeJait/go-corekit/httpx"
)

// HTTPMiddleware traces each request and records the standard HTTP server
// metrics, with otelhttp. A trace started by the caller (traceparent header)
// is continued. Put it first in the chain, so the span covers the other
// middleware:
//
//	h := httpx.Chain(mux, otelkit.HTTPMiddleware(), httpx.RequestID(), httpx.AccessLog(log), ...)
//
// It works the same around Gin and Echo engines. Spans are named after the
// method ("GET"); pass otelhttp options to change that.
func HTTPMiddleware(opts ...otelhttp.Option) httpx.Middleware {
	return func(next http.Handler) http.Handler {
		return otelhttp.NewHandler(next, "http.server", append([]otelhttp.Option{
			otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string { return r.Method }),
		}, opts...)...)
	}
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
