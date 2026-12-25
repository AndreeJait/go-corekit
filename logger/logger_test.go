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

// A tracing handler around the logger's handler may add trace_id itself
// (as the otel module's LogHandler does): the field is written once.
func TestTraceIDNotDuplicated(t *testing.T) {
	var buf bytes.Buffer
	log, err := logger.New(logger.Options{Writer: &buf})
	if err != nil {
		t.Fatal(err)
	}
	outer := slog.New(addTraceID{log.Handler()})
	ctx := logger.WithTraceID(context.Background(), "trace-1")
	outer.InfoContext(ctx, "hello")
	if n := strings.Count(buf.String(), `"trace_id"`); n != 1 {
		t.Fatalf("trace_id written %d times: %s", n, buf.String())
	}
	buf.Reset()
	log.InfoContext(ctx, "plain") // no outer handler: the logger adds it
	if !strings.Contains(buf.String(), `"trace_id":"trace-1"`) {
		t.Fatalf("trace_id missing: %s", buf.String())
	}
}

type addTraceID struct{ slog.Handler }

func (h addTraceID) Handle(ctx context.Context, r slog.Record) error {
	r.AddAttrs(slog.String("trace_id", "trace-1"))
	return h.Handler.Handle(ctx, r)
}

func TestLevelVarChangesLevelLive(t *testing.T) {
	var buf bytes.Buffer
	lv := new(slog.LevelVar)
	log, err := logger.New(logger.Options{Writer: &buf, Level: "warn", LevelVar: lv})
	if err != nil {
		t.Fatal(err)
	}
	if lv.Level() != slog.LevelWarn {
		t.Fatalf("LevelVar = %v, want WARN from Options.Level", lv.Level())
	}
	log.Info("hidden")
	lv.Set(slog.LevelDebug)
	log.Debug("shown")
	lv.Set(slog.LevelInfo)
	log.Debug("hidden again")
	out := buf.String()
	if strings.Contains(out, "hidden") || !strings.Contains(out, "shown") {
		t.Fatalf("output = %q, want only the debug line logged while the level was debug", out)
	}
}
