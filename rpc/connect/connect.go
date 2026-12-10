// Package connect serves and calls RPC services with connect-go: one
// handler speaks gRPC, gRPC-Web and the Connect protocol (HTTP/JSON), so
// grpc-go clients, browsers and curl all work.
//
// It gives the go-corekit conventions to connect-go: a server that runs as
// an app component (cleartext HTTP/2, "h2c", for gRPC without TLS),
// interceptors for request id, access log, panic recovery, timeout and
// [errs] kinds ↔ RPC codes, gRPC health from a [health.Health], reflection
// (for grpcurl), and an HTTP client for connect clients.
//
// The package has the same name as connect-go; import it under another name:
//
//	import connectkit "github.com/AndreeJait/go-corekit/rpc/connect"
//
//	mux := http.NewServeMux()
//	mux.Handle(ordersv1connect.NewOrderServiceHandler(svc, connectkit.ServerOptions(log, 10*time.Second)))
//	connectkit.MountHealthAndReflection(mux, checks, ordersv1connect.OrderServiceName)
//	a.Add("rpc", connectkit.NewServer(":8081", mux))
package connect

import (
	"net"
	"net/http"
	"time"

	"github.com/AndreeJait/go-corekit/httpx"
)

// NewServer returns an [httpx.Server] (an app component) for RPC handlers.
// It speaks HTTP/1.1 and cleartext HTTP/2 (h2c), which gRPC needs without
// TLS. Read and write timeouts are off, so long streams are not cut: limit
// calls with [Timeout] or [ServerOptions] instead. The read-header (5 s)
// and idle (120 s) timeouts of httpx stay.
func NewServer(addr string, h http.Handler) *httpx.Server {
	s := httpx.NewServer(addr, h)
	s.HTTP.ReadTimeout = 0
	s.HTTP.WriteTimeout = 0
	s.HTTP.Protocols = new(http.Protocols)
	s.HTTP.Protocols.SetHTTP1(true)
	s.HTTP.Protocols.SetUnencryptedHTTP2(true)
	return s
}

// NewHTTPClient returns an *http.Client for connect clients. It speaks
// HTTP/2 on https:// URLs and cleartext HTTP/2 (h2c) on http:// URLs, so
// the gRPC protocol works with servers made by [NewServer] or grpc-go.
//
// Connecting is limited (dial 5 s, TLS handshake 5 s); the calls are not,
// so streams can run long. Give calls a deadline with the context or the
// [Timeout] interceptor.
func NewHTTPClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	t.TLSHandshakeTimeout = 5 * time.Second
	t.IdleConnTimeout = 90 * time.Second
	t.Protocols = new(http.Protocols)
	t.Protocols.SetHTTP2(true)
	t.Protocols.SetUnencryptedHTTP2(true)
	return &http.Client{Transport: t}
}
