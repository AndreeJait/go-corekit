//go:build unix

package app_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/app"
)

// An HTTP server and a worker stop cleanly on SIGTERM, and a request that is
// in flight when the signal arrives still gets its response.
func TestSIGTERMStopsHTTPAndWorker(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	inHandler := make(chan struct{})
	srv := &http.Server{
		ReadHeaderTimeout: time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			close(inHandler)
			time.Sleep(100 * time.Millisecond) // still working when SIGTERM arrives
			_, _ = io.WriteString(w, "done")
		}),
	}
	httpComponent := app.ComponentFunc(func(ctx context.Context) error {
		errc := make(chan error, 1)
		go func() { errc <- srv.Serve(ln) }()
		select {
		case err := <-errc:
			return err
		case <-ctx.Done():
		}
		sctx, cancel := app.ShutdownContext(ctx)
		defer cancel()
		return srv.Shutdown(sctx)
	})

	var ticks, workerStopped atomic.Int32
	workerComponent := app.ComponentFunc(func(ctx context.Context) error {
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				workerStopped.Store(1)
				return nil
			case <-tick.C:
				ticks.Add(1)
			}
		}
	})

	a := app.New(quiet(), app.WithStopTimeout(5*time.Second))
	a.Add("http", httpComponent)
	a.Add("worker", workerComponent)

	runErr := make(chan error, 1)
	go func() { runErr <- a.Run(context.Background()) }()

	for ticks.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	respBody := make(chan string, 1)
	go func() {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+ln.Addr().String(), nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			respBody <- "error: " + err.Error()
			return
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		respBody <- string(b)
	}()

	<-inHandler
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("Run = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("app did not stop")
	}
	if got := <-respBody; got != "done" {
		t.Fatalf("in-flight request got %q", got)
	}
	if workerStopped.Load() != 1 || ticks.Load() == 0 {
		t.Fatalf("worker stopped=%d ticks=%d", workerStopped.Load(), ticks.Load())
	}
	if _, err := net.DialTimeout("tcp", ln.Addr().String(), 100*time.Millisecond); err == nil {
		t.Fatal("server still accepting connections")
	} else if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Logf("dial after stop: %v", err)
	}
}
