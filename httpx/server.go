// Package httpx runs a net/http server as an [app.Component] and gives it a
// small middleware set (request id, access log, panic recovery, timeout)
// plus JSON and error helpers that map [errs] kinds to status codes.
//
//	mux := http.NewServeMux()
//	mux.Handle("POST /orders", httpx.Handle(createOrder))
//	h := httpx.Chain(mux, httpx.RequestID(), httpx.AccessLog(log), httpx.Recover(log), httpx.Timeout(10*time.Second))
//	a.Add("http", httpx.NewServer(":8080", h))
package httpx

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/AndreeJait/go-corekit/app"
)

var _ app.Component = (*Server)(nil)

// Server is an HTTP server that runs as an [app.Component].
type Server struct {
	// HTTP is the underlying server. NewServer sets safe timeouts; change
	// its fields before Run if needed.
	HTTP *http.Server
}

// NewServer returns a Server on addr with these timeouts: read header 5s,
// read 30s, write 60s, idle 120s.
func NewServer(addr string, h http.Handler) *Server {
	return &Server{HTTP: &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}}
}

// Run listens on the server's address and serves until ctx is canceled,
// then shuts down gracefully within [app.ShutdownContext].
func (s *Server) Run(ctx context.Context) error {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", s.HTTP.Addr)
	if err != nil {
		return err
	}
	return s.Serve(ctx, ln)
}

// Serve is [Server.Run] on an existing listener, for example one on port 0
// in tests. It closes ln.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	if s.HTTP.BaseContext == nil {
		base := context.WithoutCancel(ctx) // keep values (logger fields); cancel is handled by Shutdown
		s.HTTP.BaseContext = func(net.Listener) context.Context { return base }
	}
	errc := make(chan error, 1)
	go func() { errc <- s.HTTP.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := app.ShutdownContext(ctx)
	defer cancel()
	if err := s.HTTP.Shutdown(sctx); err != nil {
		_ = s.HTTP.Close()
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
