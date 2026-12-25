// Package logger sets up a [log/slog] logger and adds fields from the
// context (request id, trace id, and your own) to every record.
//
// Log with the Context variants of slog so the fields are picked up:
//
//	log, _ := logger.New(logger.Options{Format: "json", Level: "info"})
//	ctx = logger.WithRequestID(ctx, "req-1")
//	log.InfoContext(ctx, "order created") // ... "request_id":"req-1"
package logger

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
)

// Field names added from the context.
const (
	RequestIDKey = "request_id"
	TraceIDKey   = "trace_id"
)

// Options configures [New]. The zero value logs JSON at info level to stdout.
type Options struct {
	// Format is "json" (default) or "text".
	Format string
	// Level is "debug", "info" (default), "warn" or "error".
	Level string
	// Writer defaults to os.Stdout.
	Writer io.Writer
	// AddSource adds the file and line of the log call.
	AddSource bool
	// LevelVar, if set, holds the level: New sets it to Level, and setting
	// it later changes the level of the running logger (see the debug
	// package's /debug/loglevel). Nil means the level is fixed.
	LevelVar *slog.LevelVar
}

// New returns a logger that adds context fields to every record.
func New(opts Options) (*slog.Logger, error) {
	level, err := ParseLevel(opts.Level)
	if err != nil {
		return nil, err
	}
	w := opts.Writer
	if w == nil {
		w = os.Stdout
	}
	var lv slog.Leveler = level
	if opts.LevelVar != nil {
		opts.LevelVar.Set(level)
		lv = opts.LevelVar
	}
	ho := &slog.HandlerOptions{Level: lv, AddSource: opts.AddSource}
	var h slog.Handler
	switch strings.ToLower(opts.Format) {
	case "", "json":
		h = slog.NewJSONHandler(w, ho)
	case "text":
		h = slog.NewTextHandler(w, ho)
	default:
		return nil, fmt.Errorf("logger: unknown format %q (want json or text)", opts.Format)
	}
	return slog.New(NewContextHandler(h)), nil
}

// ParseLevel parses "debug", "info", "warn" or "error" (any case).
// An empty string is info.
func ParseLevel(s string) (slog.Level, error) {
	if s == "" {
		return slog.LevelInfo, nil
	}
	var l slog.Level
	if err := l.UnmarshalText([]byte(s)); err != nil {
		return 0, fmt.Errorf("logger: %w", err)
	}
	return l, nil
}

type ctxKey int

const (
	attrsKey ctxKey = iota
	requestIDKey
	traceIDKey
)

// WithAttrs returns a context whose log records get attrs added.
// Attrs add up when called more than once.
func WithAttrs(ctx context.Context, attrs ...slog.Attr) context.Context {
	old, _ := ctx.Value(attrsKey).([]slog.Attr)
	all := make([]slog.Attr, 0, len(old)+len(attrs))
	all = append(all, old...)
	all = append(all, attrs...)
	return context.WithValue(ctx, attrsKey, all)
}

// WithRequestID stores a request id in the context.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey, id)
}

// RequestID returns the request id stored in ctx, or "".
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

// WithTraceID stores a trace id in the context.
func WithTraceID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, traceIDKey, id)
}

// TraceID returns the trace id stored in ctx, or "".
func TraceID(ctx context.Context) string {
	id, _ := ctx.Value(traceIDKey).(string)
	return id
}

// NewContextHandler wraps h so that each record gets the request id, trace id
// and attrs stored in its context. The trace id is skipped if the record
// already has a trace_id (added by a tracing handler around this one).
func NewContextHandler(h slog.Handler) slog.Handler {
	return contextHandler{h}
}

type contextHandler struct{ slog.Handler }

func (h contextHandler) Handle(ctx context.Context, r slog.Record) error {
	if id := RequestID(ctx); id != "" {
		r.AddAttrs(slog.String(RequestIDKey, id))
	}
	if id := TraceID(ctx); id != "" && !hasAttr(r, TraceIDKey) {
		r.AddAttrs(slog.String(TraceIDKey, id))
	}
	if attrs, ok := ctx.Value(attrsKey).([]slog.Attr); ok {
		r.AddAttrs(attrs...)
	}
	return h.Handler.Handle(ctx, r)
}

// hasAttr reports whether r already has a top-level attr named key, for
// example a trace_id added by a tracing handler that wraps this one.
func hasAttr(r slog.Record, key string) bool {
	found := false
	r.Attrs(func(a slog.Attr) bool {
		found = a.Key == key
		return !found
	})
	return found
}

func (h contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return contextHandler{h.Handler.WithAttrs(attrs)}
}

func (h contextHandler) WithGroup(name string) slog.Handler {
	return contextHandler{h.Handler.WithGroup(name)}
}
