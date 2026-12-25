package debug_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/debug"
)

func get(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

func TestLocalAddr(t *testing.T) {
	for in, want := range map[string]string{
		":6060":          "127.0.0.1:6060",
		"0.0.0.0:6060":   "0.0.0.0:6060",
		"localhost:6060": "localhost:6060",
		"[::1]:6060":     "[::1]:6060",
		"bad":            "bad",
	} {
		if got := debug.LocalAddr(in); got != want {
			t.Errorf("LocalAddr(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEndpoints(t *testing.T) {
	h := debug.Handler()
	for _, path := range []string{"/debug/pprof/", "/debug/pprof/cmdline", "/debug/vars", "/debug/runtime", "/debug/buildinfo"} {
		if rec := get(t, h, http.MethodGet, path, ""); rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, rec.Code)
		}
	}

	var rt debug.Runtime
	if err := json.Unmarshal(get(t, h, http.MethodGet, "/debug/runtime", "").Body.Bytes(), &rt); err != nil {
		t.Fatal(err)
	}
	if rt.Goroutines < 1 || rt.GOMAXPROCS < 1 || rt.HeapAlloc == 0 || rt.GoVersion == "" {
		t.Errorf("runtime = %+v, want goroutines, gomaxprocs, heap and Go version", rt)
	}

	var bi debug.BuildInfo
	if err := json.Unmarshal(get(t, h, http.MethodGet, "/debug/buildinfo", "").Body.Bytes(), &bi); err != nil {
		t.Fatal(err)
	}
	if bi.GoVersion == "" || bi.Path == "" {
		t.Errorf("buildinfo = %+v, want Go version and path", bi)
	}

	if !strings.Contains(get(t, h, http.MethodGet, "/debug/vars", "").Body.String(), `"memstats"`) {
		t.Error("/debug/vars has no memstats")
	}
	if rec := get(t, h, http.MethodGet, "/debug/loglevel", ""); rec.Code != http.StatusNotFound {
		t.Errorf("loglevel without WithLogLevel = %d, want 404", rec.Code)
	}
}

func TestProfilesDownload(t *testing.T) {
	h := debug.Handler()
	for _, path := range []string{"/debug/pprof/heap", "/debug/pprof/goroutine", "/debug/pprof/profile?seconds=1"} {
		rec := get(t, h, http.MethodGet, path, "")
		b := rec.Body.Bytes()
		if rec.Code != http.StatusOK || len(b) < 2 || b[0] != 0x1f || b[1] != 0x8b {
			t.Errorf("GET %s = %d, %d bytes, want a gzipped profile", path, rec.Code, len(b))
		}
	}
}

func TestLogLevel(t *testing.T) {
	lv := new(slog.LevelVar)
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: lv}))
	h := debug.Handler(debug.WithLogLevel(lv))

	if body := get(t, h, http.MethodGet, "/debug/loglevel", "").Body.String(); !strings.Contains(body, `"INFO"`) {
		t.Fatalf("GET = %s, want INFO", body)
	}
	log.Debug("before")
	if rec := get(t, h, http.MethodPut, "/debug/loglevel", `{"level":"debug"}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"DEBUG"`) {
		t.Fatalf("PUT debug = %d %s", rec.Code, rec.Body)
	}
	log.Debug("during")
	get(t, h, http.MethodPut, "/debug/loglevel", `{"level":"info"}`)
	log.Debug("after")
	if out := buf.String(); strings.Contains(out, "before") || strings.Contains(out, "after") || !strings.Contains(out, "during") {
		t.Errorf("log = %q, want only the line logged at debug level", out)
	}

	for _, body := range []string{`{"level":"loud"}`, `not json`, ``} {
		if rec := get(t, h, http.MethodPut, "/debug/loglevel", body); rec.Code != http.StatusBadRequest {
			t.Errorf("PUT %q = %d, want 400", body, rec.Code)
		}
	}
	if lv.Level() != slog.LevelInfo {
		t.Errorf("level = %v after bad PUTs, want INFO", lv.Level())
	}
	if rec := get(t, h, http.MethodPost, "/debug/loglevel", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST = %d, want 405", rec.Code)
	}
}

func TestWithHandler(t *testing.T) {
	h := debug.Handler(debug.WithHandler("GET /debug/extra", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})))
	if body := get(t, h, http.MethodGet, "/debug/extra", "").Body.String(); body != "ok" {
		t.Errorf("extra = %q", body)
	}
}

func TestNewServerBindsLocalhost(t *testing.T) {
	s := debug.NewServer(":0")
	if s.HTTP.Addr != "127.0.0.1:0" {
		t.Errorf("addr = %q, want 127.0.0.1:0", s.HTTP.Addr)
	}
	if s.HTTP.WriteTimeout != 0 {
		t.Errorf("write timeout = %v, want 0 so long profiles work", s.HTTP.WriteTimeout)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run = %v", err)
	}
}
