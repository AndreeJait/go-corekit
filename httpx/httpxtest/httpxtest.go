// Package httpxtest is a shared test suite for HTTP server adapters: the
// plain net/http setup of [httpx], and the Gin and Echo modules. It checks
// that every adapter answers the same way: errs kinds → status and JSON
// body, panic → 500, request id, access log, timeout, JSON decoding.
//
//	func TestSuite(t *testing.T) {
//		httpxtest.Run(t, func(t *testing.T, opts httpxtest.Options) http.Handler {
//			e := gin.New()
//			for _, rt := range opts.Routes {
//				e.Handle(rt.Method, rt.Path, ginkit.Handle(func(c *gin.Context) error {
//					return rt.Handler(c.Writer, c.Request)
//				}))
//			}
//			return httpx.Chain(e, httpx.RequestID(), httpx.AccessLog(opts.Log), httpx.Recover(opts.Log), httpx.Timeout(opts.Timeout))
//		})
//	}
package httpxtest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/httpx"
	"github.com/AndreeJait/go-corekit/logger"
)

// Route is one route the suite needs. Path is static (no parameters), so it
// reads the same in every router.
type Route struct {
	Method  string
	Path    string
	Handler httpx.HandlerFunc
}

// Options is what the suite gives the adapter to build a handler from.
type Options struct {
	// Routes must be mounted with the framework's own handler type, so its
	// error path is tested: an error returned by Handler must be written
	// like [httpx.WriteError] does.
	Routes []Route
	// Log is the logger for the access log and panic recovery.
	Log *slog.Logger
	// Timeout is the request timeout to apply.
	Timeout time.Duration
}

// NewHandler builds the adapter's handler for one test: the routes, wrapped
// in the adapter's middleware set, outermost first: request id, access log,
// panic recovery, timeout.
type NewHandler func(t *testing.T, opts Options) http.Handler

// Run runs the suite.
func Run(t *testing.T, newHandler NewHandler) {
	t.Run("ErrorKinds", func(t *testing.T) { testErrorKinds(t, newHandler) })
	t.Run("Success", func(t *testing.T) { testSuccess(t, newHandler) })
	t.Run("Panic", func(t *testing.T) { testPanic(t, newHandler) })
	t.Run("RequestID", func(t *testing.T) { testRequestID(t, newHandler) })
	t.Run("AccessLog", func(t *testing.T) { testAccessLog(t, newHandler) })
	t.Run("Timeout", func(t *testing.T) { testTimeout(t, newHandler) })
	t.Run("DecodeJSON", func(t *testing.T) { testDecodeJSON(t, newHandler) })
	t.Run("Flush", func(t *testing.T) { testFlush(t, newHandler) })
	t.Run("UnknownRoute", func(t *testing.T) { testUnknownRoute(t, newHandler) })
}

// syncBuffer is a bytes.Buffer safe for the logger and the test to share.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type env struct {
	h   http.Handler
	log *syncBuffer
}

func setup(t *testing.T, newHandler NewHandler, timeout time.Duration, routes ...Route) env {
	t.Helper()
	buf := &syncBuffer{}
	log, err := logger.New(logger.Options{Writer: buf, Level: "debug"})
	if err != nil {
		t.Fatal(err)
	}
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	return env{h: newHandler(t, Options{Routes: routes, Log: log, Timeout: timeout}), log: buf}
}

func (e env) do(method, target, body string, header ...string) *httptest.ResponseRecorder {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequestWithContext(context.Background(), method, target, r)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func errorBody(t *testing.T, rec *httptest.ResponseRecorder) httpx.ErrorDetail {
	t.Helper()
	var b httpx.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("error body is not JSON: %v: %q", err, rec.Body)
	}
	return b.Error
}

func testErrorKinds(t *testing.T, newHandler NewHandler) {
	tests := []struct {
		err    error
		status int
		code   string
		msg    string
	}{
		{errs.New(errs.NotFound, "order 7 not found"), 404, "not_found", "order 7 not found"},
		{errs.New(errs.Invalid, "bad email"), 400, "invalid", "bad email"},
		{errs.New(errs.Conflict, "duplicate"), 409, "conflict", "duplicate"},
		{errs.New(errs.Unauthorized, "login"), 401, "unauthorized", "login"},
		{errs.New(errs.Forbidden, "no"), 403, "forbidden", "no"},
		{errs.New(errs.Unavailable, "later"), 503, "unavailable", "later"},
		{fmt.Errorf("wrapped: %w", errs.New(errs.NotFound, "gone")), 404, "not_found", "gone"},
		{errors.New("dsn=secret"), 500, "internal", "internal error"},
		{context.DeadlineExceeded, 503, "unavailable", "unavailable"},
	}
	routes := make([]Route, len(tests))
	for i, tt := range tests {
		routes[i] = Route{http.MethodGet, fmt.Sprintf("/e%d", i), func(http.ResponseWriter, *http.Request) error { return tt.err }}
	}
	e := setup(t, newHandler, 0, routes...)
	for i, tt := range tests {
		t.Run(fmt.Sprintf("%d_%s", i, tt.code), func(t *testing.T) {
			rec := e.do(http.MethodGet, fmt.Sprintf("/e%d", i), "")
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d", rec.Code, tt.status)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("Content-Type = %q", ct)
			}
			d := errorBody(t, rec)
			if d.Code != tt.code || d.Message != tt.msg {
				t.Fatalf("body = %+v, want code %q message %q", d, tt.code, tt.msg)
			}
			if id := rec.Header().Get(httpx.RequestIDHeader); id == "" || d.RequestID != id {
				t.Fatalf("body request_id %q, header %q", d.RequestID, id)
			}
		})
	}
}

func testSuccess(t *testing.T, newHandler NewHandler) {
	e := setup(t, newHandler, 0, Route{http.MethodGet, "/ok", func(w http.ResponseWriter, _ *http.Request) error {
		httpx.WriteJSON(w, http.StatusCreated, map[string]string{"id": "o-1"})
		return nil
	}})
	rec := e.do(http.MethodGet, "/ok", "")
	if rec.Code != http.StatusCreated || strings.TrimSpace(rec.Body.String()) != `{"id":"o-1"}` {
		t.Fatalf("status %d body %q", rec.Code, rec.Body)
	}
}

func testPanic(t *testing.T, newHandler NewHandler) {
	e := setup(t, newHandler, 0, Route{http.MethodGet, "/panic", func(http.ResponseWriter, *http.Request) error {
		panic("nil map")
	}})
	rec := e.do(http.MethodGet, "/panic", "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	d := errorBody(t, rec)
	if d.Code != "internal" || d.RequestID == "" {
		t.Fatalf("body = %+v", d)
	}
	logs := e.log.String()
	for _, want := range []string{"panic in http handler", "nil map", "stack", `"request_id":"` + d.RequestID} {
		if !strings.Contains(logs, want) {
			t.Errorf("log missing %q:\n%s", want, logs)
		}
	}
	// The server keeps working after a panic.
	if rec := e.do(http.MethodGet, "/panic", ""); rec.Code != http.StatusInternalServerError {
		t.Fatalf("second request: status = %d", rec.Code)
	}
}

func testRequestID(t *testing.T, newHandler NewHandler) {
	var mu sync.Mutex
	var seen string
	e := setup(t, newHandler, 0, Route{http.MethodGet, "/id", func(_ http.ResponseWriter, r *http.Request) error {
		mu.Lock()
		defer mu.Unlock()
		seen = logger.RequestID(r.Context())
		return nil
	}})
	tests := []struct {
		name string
		in   string
		keep bool
	}{
		{"missing", "", false},
		{"valid", "abc-123", true},
		{"space", "has space", false},
		{"too long", strings.Repeat("x", 129), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var rec *httptest.ResponseRecorder
			if tt.in == "" {
				rec = e.do(http.MethodGet, "/id", "")
			} else {
				rec = e.do(http.MethodGet, "/id", "", httpx.RequestIDHeader, tt.in)
			}
			got := rec.Header().Get(httpx.RequestIDHeader)
			mu.Lock()
			defer mu.Unlock()
			if got == "" || got != seen {
				t.Fatalf("header %q, handler context %q", got, seen)
			}
			if (got == tt.in) != tt.keep {
				t.Fatalf("got %q for input %q", got, tt.in)
			}
		})
	}
}

func testAccessLog(t *testing.T, newHandler NewHandler) {
	e := setup(t, newHandler, 0, Route{http.MethodPost, "/pots", func(w http.ResponseWriter, _ *http.Request) error {
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, "short and stout")
		return nil
	}})
	e.do(http.MethodPost, "/pots?x=1", "", httpx.RequestIDHeader, "r-1")

	var rec map[string]any
	for line := range strings.Lines(e.log.String()) {
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil && m["msg"] == "http request" {
			if rec != nil {
				t.Fatalf("more than one access log line:\n%s", e.log)
			}
			rec = m
		}
	}
	if rec == nil {
		t.Fatalf("no access log line:\n%s", e.log)
	}
	want := map[string]any{"level": "WARN", "method": "POST", "path": "/pots", "status": 418.0, "bytes": 15.0, "request_id": "r-1"}
	for k, v := range want {
		if rec[k] != v {
			t.Errorf("%s = %v, want %v", k, rec[k], v)
		}
	}
	if _, ok := rec["duration"]; !ok {
		t.Error("no duration")
	}
}

func testTimeout(t *testing.T, newHandler NewHandler) {
	e := setup(t, newHandler, 20*time.Millisecond, Route{http.MethodGet, "/slow", func(_ http.ResponseWriter, r *http.Request) error {
		if _, ok := r.Context().Deadline(); !ok {
			return errors.New("no deadline")
		}
		<-r.Context().Done()
		return fmt.Errorf("query: %w", r.Context().Err())
	}})
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- e.do(http.MethodGet, "/slow", "") }()
	select {
	case rec := <-done:
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", rec.Code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout was not applied")
	}
}

func testDecodeJSON(t *testing.T, newHandler NewHandler) {
	type order struct {
		Item string `json:"item"`
	}
	e := setup(t, newHandler, 0, Route{http.MethodPost, "/orders", func(w http.ResponseWriter, r *http.Request) error {
		var in order
		if err := httpx.DecodeJSON(r, &in); err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusCreated, in)
		return nil
	}})
	if rec := e.do(http.MethodPost, "/orders", `{"item":"tea"}`); rec.Code != 201 || strings.TrimSpace(rec.Body.String()) != `{"item":"tea"}` {
		t.Fatalf("valid body: status %d body %q", rec.Code, rec.Body)
	}
	rec := e.do(http.MethodPost, "/orders", `{"item":`)
	if d := errorBody(t, rec); rec.Code != 400 || d.Code != "invalid" || d.Message != "request body is not valid JSON" {
		t.Fatalf("invalid body: status %d body %+v", rec.Code, d)
	}
}

func testFlush(t *testing.T, newHandler NewHandler) {
	e := setup(t, newHandler, 0, Route{http.MethodGet, "/stream", func(w http.ResponseWriter, _ *http.Request) error {
		_, _ = io.WriteString(w, "a")
		return http.NewResponseController(w).Flush()
	}})
	rec := e.do(http.MethodGet, "/stream", "")
	if rec.Code != 200 || !rec.Flushed || rec.Body.String() != "a" {
		t.Fatalf("status %d flushed %v body %q", rec.Code, rec.Flushed, rec.Body)
	}
}

func testUnknownRoute(t *testing.T, newHandler NewHandler) {
	e := setup(t, newHandler, 0, Route{http.MethodGet, "/known", func(http.ResponseWriter, *http.Request) error { return nil }})
	if rec := e.do(http.MethodGet, "/unknown", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}
