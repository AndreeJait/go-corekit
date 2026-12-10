package logger_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/AndreeJait/go-corekit/logger"
)

func TestContextFields(t *testing.T) {
	var buf bytes.Buffer
	log, err := logger.New(logger.Options{Writer: &buf})
	if err != nil {
		t.Fatal(err)
	}
	ctx := logger.WithRequestID(context.Background(), "req-1")
	ctx = logger.WithTraceID(ctx, "trace-1")
	ctx = logger.WithAttrs(ctx, slog.String("user", "u1"))
	ctx = logger.WithAttrs(ctx, slog.Int("n", 2))
	log.With("svc", "orders").InfoContext(ctx, "hello")

	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatal(err, buf.String())
	}
	want := map[string]any{"request_id": "req-1", "trace_id": "trace-1", "user": "u1", "n": 2.0, "svc": "orders", "msg": "hello"}
	for k, v := range want {
		if rec[k] != v {
			t.Errorf("%s = %v, want %v", k, rec[k], v)
		}
	}
}

func TestNoContextFields(t *testing.T) {
	var buf bytes.Buffer
	log, _ := logger.New(logger.Options{Writer: &buf})
	log.Info("plain")
	if strings.Contains(buf.String(), "request_id") {
		t.Fatal(buf.String())
	}
}

func TestLevelAndFormat(t *testing.T) {
	var buf bytes.Buffer
	log, err := logger.New(logger.Options{Writer: &buf, Format: "TEXT", Level: "warn"})
	if err != nil {
		t.Fatal(err)
	}
	log.Info("hidden")
	log.Warn("shown")
	if out := buf.String(); strings.Contains(out, "hidden") || !strings.Contains(out, "msg=shown") {
		t.Fatal(out)
	}
	if _, err := logger.New(logger.Options{Format: "xml"}); err == nil {
		t.Error("want error for unknown format")
	}
	if _, err := logger.New(logger.Options{Level: "loud"}); err == nil {
		t.Error("want error for unknown level")
	}
}

func TestWithGroupKeepsContextFields(t *testing.T) {
	var buf bytes.Buffer
	log, _ := logger.New(logger.Options{Writer: &buf, Format: "text"})
	ctx := logger.WithRequestID(context.Background(), "r9")
	log.WithGroup("g").InfoContext(ctx, "m")
	if !strings.Contains(buf.String(), "r9") {
		t.Fatal(buf.String())
	}
}

func Example() {
	// In a service: log, err := logger.New(logger.Options{Format: "json", Level: "info"})
	// Here the time is dropped so the output is stable.
	log := slog.New(logger.NewContextHandler(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return a
		},
	})))

	ctx := logger.WithRequestID(context.Background(), "req-42")
	log.InfoContext(ctx, "order created", "order_id", 7)
	// Output:
	// level=INFO msg="order created" order_id=7 request_id=req-42
}
