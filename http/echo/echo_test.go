package echo_test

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

	"github.com/labstack/echo/v5"

	"github.com/AndreeJait/go-corekit/errs"
	echokit "github.com/AndreeJait/go-corekit/http/echo"
	"github.com/AndreeJait/go-corekit/httpx"
	"github.com/AndreeJait/go-corekit/httpx/httpxtest"
	"github.com/AndreeJait/go-corekit/logger"
)

func chain(e *echo.Echo, log *slog.Logger, timeout time.Duration) http.Handler {
	return httpx.Chain(e, httpx.RequestID(), httpx.AccessLog(log), httpx.Recover(log), httpx.Timeout(timeout))
}

func TestSuite(t *testing.T) {
	httpxtest.Run(t, func(_ *testing.T, opts httpxtest.Options) http.Handler {
		e := echokit.New()
		for _, rt := range opts.Routes {
			e.Add(rt.Method, rt.Path, func(c *echo.Context) error {
				return rt.Handler(c.Response(), c.Request())
			})
		}
		return chain(e, opts.Log, opts.Timeout)
	})
}

func newLog(buf *bytes.Buffer) *slog.Logger {
	log, _ := logger.New(logger.Options{Writer: buf, Level: "debug"})
	return log
}

func serve(h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	h.ServeHTTP(rec, req)
	return rec
}

func errorBody(t *testing.T, rec *httptest.ResponseRecorder) httpx.ErrorDetail {
	t.Helper()
	var b httpx.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("not JSON: %v: %q", err, rec.Body)
	}
	return b.Error
}

func TestEchoErrors(t *testing.T) {
	e := echokit.New()
	e.GET("/orders", func(c *echo.Context) error { return c.NoContent(http.StatusOK) })
	e.POST("/bind", func(c *echo.Context) error {
		var in struct {
			Qty int `json:"qty"`
		}
		return c.Bind(&in)
	})
	e.GET("/teapot", func(*echo.Context) error {
		return echo.NewHTTPError(http.StatusTeapot, "no coffee")
	})
	e.GET("/forbidden", func(*echo.Context) error { return echo.ErrForbidden })
	h := chain(e, slog.New(slog.DiscardHandler), time.Second)

	tests := []struct {
		method, path, body string
		status             int
		code, msg          string
	}{
		{http.MethodGet, "/nope", "", 404, "not_found", "route not found"},
		{http.MethodPut, "/orders", "", 405, "method_not_allowed", "method not allowed"},
		{http.MethodPost, "/bind", `{"qty":"two"}`, 400, "invalid", ""},
		{http.MethodGet, "/teapot", "", 418, "i'm_a_teapot", "no coffee"},
		{http.MethodGet, "/forbidden", "", 403, "forbidden", "forbidden"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := serve(h, tt.method, tt.path, tt.body)
			d := errorBody(t, rec)
			if rec.Code != tt.status || d.Code != tt.code || (tt.msg != "" && d.Message != tt.msg) {
				t.Fatalf("status %d body %+v, want %d %s %q", rec.Code, d, tt.status, tt.code, tt.msg)
			}
			if d.RequestID == "" || d.RequestID != rec.Header().Get(httpx.RequestIDHeader) {
				t.Fatalf("request id body %q header %q", d.RequestID, rec.Header().Get(httpx.RequestIDHeader))
			}
		})
	}
}

// An errs kind wins over an Echo status in the same chain.
func TestErrsKindWins(t *testing.T) {
	e := echokit.New()
	e.GET("/", func(*echo.Context) error {
		return echo.ErrBadRequest.Wrap(errs.New(errs.Conflict, "version mismatch"))
	})
	rec := serve(chain(e, slog.New(slog.DiscardHandler), time.Second), http.MethodGet, "/", "")
	if d := errorBody(t, rec); rec.Code != 409 || d.Message != "version mismatch" {
		t.Fatalf("status %d body %+v", rec.Code, d)
	}
}

func TestEchoNativeWritesAreLogged(t *testing.T) {
	var buf bytes.Buffer
	e := echokit.New()
	e.DELETE("/orders/:id", func(c *echo.Context) error { return c.NoContent(http.StatusNoContent) })
	e.POST("/orders", func(c *echo.Context) error { return c.JSON(http.StatusCreated, map[string]string{"id": "o-1"}) })
	h := chain(e, newLog(&buf), time.Second)

	if rec := serve(h, http.MethodDelete, "/orders/7", ""); rec.Code != 204 {
		t.Fatalf("DELETE status %d", rec.Code)
	}
	if rec := serve(h, http.MethodPost, "/orders", ""); rec.Code != 201 {
		t.Fatalf("POST status %d", rec.Code)
	}
	logs := buf.String()
	for _, want := range []string{`"path":"/orders/7","status":204`, `"path":"/orders","status":201`} {
		if !strings.Contains(logs, want) {
			t.Errorf("log missing %s:\n%s", want, logs)
		}
	}
}

func TestTimeoutOnGroup(t *testing.T) {
	e := echokit.New()
	slow := e.Group("/reports", echokit.Timeout(20*time.Millisecond))
	slow.GET("/big", func(c *echo.Context) error {
		ctx := c.Request().Context()
		<-ctx.Done()
		return ctx.Err()
	})
	if rec := serve(chain(e, slog.New(slog.DiscardHandler), time.Hour), http.MethodGet, "/reports/big", ""); rec.Code != 503 {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestErrorAfterWriteIsOnlyLogged(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(newLog(&buf))
	defer slog.SetDefault(prev)

	e := echokit.New()
	e.GET("/", func(c *echo.Context) error {
		_ = c.String(http.StatusOK, "partial")
		return errors.New("broken pipe")
	})
	rec := serve(chain(e, slog.New(slog.DiscardHandler), time.Second), http.MethodGet, "/", "")
	if rec.Code != 200 || rec.Body.String() != "partial" {
		t.Fatalf("status %d body %q", rec.Code, rec.Body)
	}
	if !strings.Contains(buf.String(), "broken pipe") {
		t.Fatalf("error not logged: %s", buf.String())
	}
}

func TestDecodeJSON(t *testing.T) {
	e := echokit.New()
	e.POST("/", func(c *echo.Context) error {
		var in struct{ Qty int }
		return echokit.DecodeJSON(c, &in)
	})
	rec := serve(e, http.MethodPost, "/", `{"Qty":"two"}`)
	if d := errorBody(t, rec); rec.Code != 400 || d.Message != `field "Qty" has the wrong type` {
		t.Fatalf("status %d body %+v", rec.Code, d)
	}
}

func TestServerRunsAndStops(t *testing.T) {
	e := echokit.New()
	e.GET("/ping", func(c *echo.Context) error { return c.String(http.StatusOK, "pong") })
	srv := echokit.NewServer("", e, httpx.RequestID())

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
	createOrder := func(c *echo.Context) error {
		var in struct {
			Item string `json:"item"`
		}
		if err := echokit.DecodeJSON(c, &in); err != nil {
			return err
		}
		if in.Item == "" {
			return errs.New(errs.Invalid, "item is required")
		}
		return c.JSON(http.StatusCreated, map[string]string{"id": "o-1", "item": in.Item})
	}

	e := echokit.New()
	e.POST("/orders", createOrder)
	log := slog.New(slog.DiscardHandler)
	h := httpx.Chain(e, httpx.RequestID(), httpx.AccessLog(log), httpx.Recover(log), httpx.Timeout(10*time.Second))
	// In a service: a.Add("http", echokit.NewServer(":8080", e, httpx.RequestID(), ...))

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
