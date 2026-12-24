package httpx_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/httpx"
	"github.com/AndreeJait/go-corekit/logger"
)

func newLog(buf *bytes.Buffer) *slog.Logger {
	log, _ := logger.New(logger.Options{Writer: buf, Level: "debug"})
	return log
}

func serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func errorBody(t *testing.T, rec *httptest.ResponseRecorder) httpx.ErrorDetail {
	t.Helper()
	var b httpx.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("%v: %s", err, rec.Body)
	}
	return b.Error
}

func TestErrsKindToStatus(t *testing.T) {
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
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			h := httpx.Handle(func(http.ResponseWriter, *http.Request) error { return tt.err })
			rec := serve(h, httptest.NewRequest(http.MethodGet, "/", nil))
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d", rec.Code, tt.status)
			}
			if d := errorBody(t, rec); d.Code != tt.code || d.Message != tt.msg {
				t.Fatalf("body = %+v", d)
			}
		})
	}
}

func TestRecoverPanic(t *testing.T) {
	var buf bytes.Buffer
	h := httpx.Chain(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("nil map") }),
		httpx.RequestID(), httpx.Recover(newLog(&buf)))
	rec := serve(h, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	d := errorBody(t, rec)
	if d.Code != "internal" || d.RequestID == "" {
		t.Fatalf("body = %+v", d)
	}
	logs := buf.String()
	for _, want := range []string{"panic in http handler", "nil map", "stack", `"request_id":"` + d.RequestID} {
		if !strings.Contains(logs, want) {
			t.Errorf("log missing %q:\n%s", want, logs)
		}
	}
}

func TestRecoverAfterHeadersKeepsStatus(t *testing.T) {
	var buf bytes.Buffer
	h := httpx.Recover(newLog(&buf))(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		panic("late")
	}))
	if rec := serve(h, httptest.NewRequest(http.MethodGet, "/", nil)); rec.Code != http.StatusAccepted || rec.Body.Len() != 0 {
		t.Fatalf("status=%d body=%q", rec.Code, rec.Body)
	}
}

func TestRecoverPassesAbortHandler(t *testing.T) {
	h := httpx.Recover(slog.New(slog.DiscardHandler))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	defer func() {
		if r := recover(); r != http.ErrAbortHandler { //nolint:errorlint // sentinel
			t.Fatalf("recover = %v", r)
		}
	}()
	serve(h, httptest.NewRequest(http.MethodGet, "/", nil))
}

func TestRequestID(t *testing.T) {
	var seen string
	h := httpx.RequestID()(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = logger.RequestID(r.Context())
	}))
	tests := []struct {
		in       string
		keep     bool
		testName string
	}{
		{"", false, "missing"},
		{"abc-123", true, "valid"},
		{"has space", false, "space"},
		{strings.Repeat("x", 129), false, "too long"},
	}
	for _, tt := range tests {
		t.Run(tt.testName, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tt.in != "" {
				req.Header.Set(httpx.RequestIDHeader, tt.in)
			}
			rec := serve(h, req)
			got := rec.Header().Get(httpx.RequestIDHeader)
			if got != seen || got == "" {
				t.Fatalf("header %q, context %q", got, seen)
			}
			if (got == tt.in) != tt.keep {
				t.Fatalf("got %q for input %q", got, tt.in)
			}
		})
	}
}

func TestAccessLog(t *testing.T) {
	var buf bytes.Buffer
	h := httpx.Chain(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, "short and stout")
	}), httpx.RequestID(), httpx.AccessLog(newLog(&buf)))
	req := httptest.NewRequest(http.MethodPost, "/pots?x=1", nil)
	req.Header.Set(httpx.RequestIDHeader, "r-1")
	serve(h, req)

	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatal(err, buf.String())
	}
	want := map[string]any{"msg": "http request", "level": "WARN", "method": "POST", "path": "/pots", "status": 418.0, "bytes": 15.0, "request_id": "r-1"}
	for k, v := range want {
		if rec[k] != v {
			t.Errorf("%s = %v, want %v", k, rec[k], v)
		}
	}
	if _, ok := rec["duration"]; !ok {
		t.Error("no duration")
	}
}

func TestAccessLogDefaultStatus(t *testing.T) {
	var buf bytes.Buffer
	h := httpx.AccessLog(newLog(&buf))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	serve(h, httptest.NewRequest(http.MethodGet, "/", nil))
	if !strings.Contains(buf.String(), `"status":200`) || !strings.Contains(buf.String(), `"level":"INFO"`) {
		t.Fatal(buf.String())
	}
}

func TestTimeout(t *testing.T) {
	h := httpx.Timeout(20 * time.Millisecond)(httpx.Handle(func(_ http.ResponseWriter, r *http.Request) error {
		if _, ok := r.Context().Deadline(); !ok {
			return errors.New("no deadline")
		}
		<-r.Context().Done()
		return fmt.Errorf("query: %w", r.Context().Err())
	}))
	rec := serve(h, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestDecodeJSON(t *testing.T) {
	type order struct {
		Item string `json:"item"`
		Qty  int    `json:"qty"`
	}
	tests := []struct {
		body string
		msg  string // "" = no error
	}{
		{`{"item":"tea","qty":2}`, ""},
		{``, "request body is empty"},
		{`{"item":`, "request body is not valid JSON"},
		{`{"item" "tea"}`, "request body is not valid JSON"},
		{`{"qty":"two"}`, `field "qty" has the wrong type`},
		{`{"qty":1} {"qty":2}`, "request body must be a single JSON value"},
		{`{"item":"` + strings.Repeat("x", httpx.MaxBodyBytes) + `"}`, "request body is too large"},
	}
	for _, tt := range tests {
		var o order
		err := httpx.DecodeJSON(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tt.body)), &o)
		if tt.msg == "" {
			if err != nil || o.Item != "tea" || o.Qty != 2 {
				t.Errorf("got %+v, %v", o, err)
			}
			continue
		}
		if errs.KindOf(err) != errs.Invalid || errs.Message(err) != tt.msg {
			t.Errorf("body %.30q: err = %v (kind %v), want %q", tt.body, err, errs.KindOf(err), tt.msg)
		}
	}
}

// Code that checks for http.Flusher or http.Hijacker (Gin, SSE and
// websocket libraries) must still find them behind the middleware.
func TestMiddlewareKeepsFlusherAndHijacker(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	mws := []httpx.Middleware{httpx.AccessLog(quiet), httpx.Recover(quiet)}

	flush := httpx.Chain(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "a")
		w.(http.Flusher).Flush()
	}), mws...)
	rec := httptest.NewRecorder()
	flush.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if !rec.Flushed {
		t.Fatal("http.Flusher did not reach the writer below")
	}

	hijacked := make(chan error, 1)
	srv := httptest.NewServer(httpx.Chain(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
		hijacked <- err
	}), mws...))
	defer srv.Close()
	if resp, err := http.Get(srv.URL); err == nil {
		resp.Body.Close()
	}
	if err := <-hijacked; err != nil {
		t.Fatalf("Hijack through the middleware: %v", err)
	}
}

func TestWriteJSONMarshalError(t *testing.T) {
	rec := httptest.NewRecorder()
	httpx.WriteJSON(rec, http.StatusOK, map[string]any{"f": func() {}})
	if rec.Code != http.StatusInternalServerError {
		t.Fatal(rec.Code)
	}
}

func TestServerGracefulShutdown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	inHandler := make(chan struct{})
	srv := httpx.NewServer("", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Value(ctxKey{}) != "base" {
			t.Error("base context values not passed to requests")
		}
		close(inHandler)
		time.Sleep(100 * time.Millisecond)
		_, _ = io.WriteString(w, "done")
	}))
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), ctxKey{}, "base"))
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	body := make(chan string, 1)
	go func() {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+ln.Addr().String(), nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			body <- err.Error()
			return
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		body <- string(b)
	}()
	<-inHandler
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Serve = %v", err)
	}
	if got := <-body; got != "done" {
		t.Fatalf("in-flight request got %q", got)
	}
}

type ctxKey struct{}

func TestRunBadAddr(t *testing.T) {
	if err := httpx.NewServer("bad:addr:x", http.NotFoundHandler()).Run(context.Background()); err == nil {
		t.Fatal("want listen error")
	}
}

func Example() {
	type createOrder struct {
		Item string `json:"item"`
	}
	create := func(w http.ResponseWriter, r *http.Request) error {
		var in createOrder
		if err := httpx.DecodeJSON(r, &in); err != nil {
			return err
		}
		if in.Item == "" {
			return errs.New(errs.Invalid, "item is required")
		}
		httpx.WriteJSON(w, http.StatusCreated, map[string]string{"id": "o-1", "item": in.Item})
		return nil
	}

	mux := http.NewServeMux()
	mux.Handle("POST /orders", httpx.Handle(create))
	log := slog.New(slog.DiscardHandler)
	h := httpx.Chain(mux, httpx.RequestID(), httpx.AccessLog(log), httpx.Recover(log), httpx.Timeout(10*time.Second))
	// In a service: a.Add("http", httpx.NewServer(":8080", h))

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

func TestWriteErrorTraceID(t *testing.T) {
	for _, tc := range []struct {
		name, traceID string
	}{{"traced", "4bf92f3577b34da6a3ce929d0e0e4736"}, {"no tracing", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			h := httpx.Chain(httpx.Handle(func(http.ResponseWriter, *http.Request) error {
				return errs.New(errs.NotFound, "order 7")
			}), httpx.RequestID())
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			if tc.traceID != "" {
				r = r.WithContext(logger.WithTraceID(r.Context(), tc.traceID))
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)

			var body map[string]map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			got, has := body["error"]["trace_id"]
			if tc.traceID == "" {
				if has || w.Header().Get(httpx.TraceIDHeader) != "" {
					t.Fatalf("no tracing, but body %s, header %q", w.Body, w.Header().Get(httpx.TraceIDHeader))
				}
				return
			}
			if got != tc.traceID || w.Header().Get(httpx.TraceIDHeader) != tc.traceID || body["error"]["request_id"] == "" {
				t.Fatalf("body %s, header %q", w.Body, w.Header().Get(httpx.TraceIDHeader))
			}
		})
	}
}
