package gin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/AndreeJait/go-corekit/errs"
	ginkit "github.com/AndreeJait/go-corekit/http/gin"
	"github.com/AndreeJait/go-corekit/httpx"
	"github.com/AndreeJait/go-corekit/httpx/httpxtest"
	"github.com/AndreeJait/go-corekit/logger"
)

func init() { gin.SetMode(gin.TestMode) }

func chain(e *gin.Engine, log *slog.Logger, timeout time.Duration) http.Handler {
	return httpx.Chain(e, httpx.RequestID(), httpx.AccessLog(log), httpx.Recover(log), httpx.Timeout(timeout))
}

func TestSuite(t *testing.T) {
	httpxtest.Run(t, func(_ *testing.T, opts httpxtest.Options) http.Handler {
		e := ginkit.New()
		for _, rt := range opts.Routes {
			e.Handle(rt.Method, rt.Path, ginkit.Handle(func(c *gin.Context) error {
				return rt.Handler(c.Writer, c.Request)
			}))
		}
		return chain(e, opts.Log, opts.Timeout)
	})
}

func newLog(buf *bytes.Buffer) *slog.Logger {
	log, _ := logger.New(logger.Options{Writer: buf, Level: "debug"})
	return log
}

func serve(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestUnknownRouteIsJSON(t *testing.T) {
	h := chain(ginkit.New(), slog.New(slog.DiscardHandler), time.Second)
	rec := serve(h, http.MethodGet, "/nope")
	var b httpx.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil || rec.Code != 404 {
		t.Fatalf("status %d body %q", rec.Code, rec.Body)
	}
	if b.Error.Code != "not_found" || b.Error.Message != "route not found" || b.Error.RequestID == "" {
		t.Fatalf("body = %+v", b.Error)
	}
}

// Gin writes a status set with c.Status only after the handlers return;
// the access log must still see it.
func TestGinNativeWritesAreLogged(t *testing.T) {
	var buf bytes.Buffer
	e := ginkit.New()
	e.DELETE("/orders/:id", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	e.POST("/orders", func(c *gin.Context) { c.JSON(http.StatusCreated, gin.H{"id": "o-1"}) })
	h := chain(e, newLog(&buf), time.Second)

	if rec := serve(h, http.MethodDelete, "/orders/7"); rec.Code != 204 {
		t.Fatalf("DELETE status %d", rec.Code)
	}
	if rec := serve(h, http.MethodPost, "/orders"); rec.Code != 201 {
		t.Fatalf("POST status %d", rec.Code)
	}
	logs := buf.String()
	for _, want := range []string{`"path":"/orders/7","status":204`, `"path":"/orders","status":201`} {
		if !strings.Contains(logs, want) {
			t.Errorf("log missing %s:\n%s", want, logs)
		}
	}
}

func TestContextHasRequestValues(t *testing.T) {
	e := ginkit.New()
	var id string
	var deadline bool
	e.GET("/", ginkit.Handle(func(c *gin.Context) error {
		var ctx context.Context = c // what handlers pass to the service layer
		id = logger.RequestID(ctx)
		_, deadline = ctx.Deadline()
		return nil
	}))
	h := chain(e, slog.New(slog.DiscardHandler), time.Second)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(httpx.RequestIDHeader, "r-9")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if id != "r-9" || !deadline {
		t.Fatalf("request id %q, deadline %v", id, deadline)
	}
}

func TestTimeoutOnGroup(t *testing.T) {
	e := ginkit.New()
	slow := e.Group("/reports", ginkit.Timeout(20*time.Millisecond))
	slow.GET("/big", ginkit.Handle(func(c *gin.Context) error {
		<-c.Done()
		return c.Err()
	}))
	h := chain(e, slog.New(slog.DiscardHandler), time.Hour)
	if rec := serve(h, http.MethodGet, "/reports/big"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestErrorAfterWriteIsOnlyLogged(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(newLog(&buf))
	defer slog.SetDefault(prev)

	e := ginkit.New()
	e.GET("/", ginkit.Handle(func(c *gin.Context) error {
		c.String(http.StatusOK, "partial")
		return errors.New("broken pipe")
	}))
	rec := serve(chain(e, slog.New(slog.DiscardHandler), time.Second), http.MethodGet, "/")
	if rec.Code != 200 || rec.Body.String() != "partial" {
		t.Fatalf("status %d body %q", rec.Code, rec.Body)
	}
	if !strings.Contains(buf.String(), "broken pipe") {
		t.Fatalf("error not logged: %s", buf.String())
	}
}

func TestDecodeJSON(t *testing.T) {
	e := ginkit.New()
	e.POST("/", ginkit.Handle(func(c *gin.Context) error {
		var in struct{ Qty int }
		return ginkit.DecodeJSON(c, &in)
	}))
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"Qty":"two"}`)))
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), `field \"Qty\" has the wrong type`) {
		t.Fatalf("status %d body %s", rec.Code, rec.Body)
	}
}

func TestServerRunsAndStops(t *testing.T) {
	e := ginkit.New()
	e.GET("/ping", func(c *gin.Context) { c.String(http.StatusOK, "pong") })
	srv := ginkit.NewServer("", e, httpx.RequestID())

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ln.Addr().String()+"/ping", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get(httpx.RequestIDHeader) == "" {
		t.Fatalf("status %d, request id %q", resp.StatusCode, resp.Header.Get(httpx.RequestIDHeader))
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func Example() {
	createOrder := func(c *gin.Context) error {
		var in struct {
			Item string `json:"item"`
		}
		if err := ginkit.DecodeJSON(c, &in); err != nil {
			return err
		}
		if in.Item == "" {
			return errs.New(errs.Invalid, "item is required")
		}
		c.JSON(http.StatusCreated, gin.H{"id": "o-1", "item": in.Item})
		return nil
	}

	e := ginkit.New()
	e.POST("/orders", ginkit.Handle(createOrder))
	log := slog.New(slog.DiscardHandler)
	h := httpx.Chain(e, httpx.RequestID(), httpx.AccessLog(log), httpx.Recover(log), httpx.Timeout(10*time.Second))
	// In a service: a.Add("http", ginkit.NewServer(":8080", e, httpx.RequestID(), ...))

	for _, body := range []string{`{"item":"tea"}`, `{}`} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/orders", strings.NewReader(body)))
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if e, ok := out["error"].(map[string]any); ok {
			delete(e, "request_id") // random
		}
		fmt.Println(rec.Code, out)
	}
	// Output:
	// 201 map[id:o-1 item:tea]
	// 400 map[error:map[code:invalid message:item is required]]
}
