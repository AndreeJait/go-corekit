package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/logger"
)

// MaxBodyBytes is the largest request body [DecodeJSON] reads.
const MaxBodyBytes = 1 << 20 // 1 MiB

// WriteJSON writes v as JSON with the given status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, `{"error":{"code":"internal","message":"internal error"}}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(b, '\n'))
}

// ErrorBody is the JSON body written by [WriteError]:
//
//	{"error":{"code":"not_found","message":"order 7 not found","request_id":"…","trace_id":"…"}}
type ErrorBody struct {
	Error ErrorDetail `json:"error"`
}

// ErrorDetail is the inside of [ErrorBody].
type ErrorDetail struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
	TraceID   string `json:"trace_id,omitempty"`
	// Fields lists the wrong input fields ([errs.Fields]).
	Fields []errs.Field `json:"fields,omitempty"`
}

// WriteError writes err as an [ErrorBody] with the status of its [errs.Kind].
// Internal errors get a generic message so causes do not leak; their full
// text is logged with slog.Default() at error level.
//
// Errors with field details (see the validate package) list them in
// "fields": [{"field":"items[1].sku","message":"is required"}].
//
// The body carries the request id (set by [RequestID]) and the trace id of
// the context ([logger.TraceID]; tracing middleware such as the otel module's
// stores it), which is also sent in the [TraceIDHeader] header. Fields with
// no value are left out.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	kind := errs.KindOf(err)
	if kind == errs.Internal {
		slog.Default().ErrorContext(r.Context(), "request failed", "err", err)
	}
	traceID := logger.TraceID(r.Context())
	if traceID != "" {
		w.Header().Set(TraceIDHeader, traceID)
	}
	WriteJSON(w, kind.HTTPStatus(), ErrorBody{Error: ErrorDetail{
		Code:      kind.String(),
		Message:   errs.Message(err),
		RequestID: w.Header().Get(RequestIDHeader),
		TraceID:   traceID,
		Fields:    errs.Fields(err),
	}})
}

// DecodeJSON reads the request body as JSON into dst. The body must be one
// JSON value of at most [MaxBodyBytes]. Errors are [errs.Invalid] with a
// message that is safe to show to the client.
func DecodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, MaxBodyBytes))
	if err := dec.Decode(dst); err != nil {
		var syntax *json.SyntaxError
		var typ *json.UnmarshalTypeError
		var tooBig *http.MaxBytesError
		switch {
		case errors.As(err, &tooBig):
			return errs.Wrap(err, errs.Invalid, "request body is too large")
		case errors.Is(err, io.EOF):
			return errs.New(errs.Invalid, "request body is empty")
		case errors.As(err, &syntax), errors.Is(err, io.ErrUnexpectedEOF):
			return errs.Wrap(err, errs.Invalid, "request body is not valid JSON")
		case errors.As(err, &typ):
			return errs.Wrap(err, errs.Invalid, fmt.Sprintf("field %q has the wrong type", typ.Field))
		}
		return errs.Wrap(err, errs.Invalid, "cannot read request body")
	}
	if dec.More() {
		return errs.New(errs.Invalid, "request body must be a single JSON value")
	}
	return nil
}

// HandlerFunc is a handler that returns an error. Use [Handle] to turn it
// into an http.Handler that writes the error with [WriteError].
type HandlerFunc func(w http.ResponseWriter, r *http.Request) error

// Handle adapts fn to http.Handler.
func Handle(fn HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := fn(w, r); err != nil {
			WriteError(w, r, err)
		}
	})
}
