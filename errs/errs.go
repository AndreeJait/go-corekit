// Package errs gives application errors a kind (NotFound, Invalid, Conflict…)
// so that transports can turn them into the right status code without the
// business code knowing about HTTP or gRPC.
//
// Create errors with [New], [Newf] or [Wrap]. Read the kind back with
// [KindOf], or test it with errors.Is:
//
//	err := errs.New(errs.NotFound, "order not found")
//	errors.Is(err, errs.NotFound) // true
//	errs.HTTPStatus(err)          // 404
//
// The kind survives wrapping with fmt.Errorf("...: %w", err).
package errs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// Kind is the category of an error. The zero value is [Internal].
//
// A Kind is itself an error, so errors.Is(err, errs.NotFound) reports whether
// err has that kind.
type Kind uint8

// Error kinds.
const (
	Internal     Kind = iota // a bug or an unexpected failure; details are not shown to clients
	Invalid                  // the input is wrong; the client must change it
	NotFound                 // the thing does not exist
	Conflict                 // the request conflicts with the current state (duplicate, version mismatch)
	Unauthorized             // the caller is not authenticated
	Forbidden                // the caller is authenticated but not allowed
	Unavailable              // a dependency is down or too slow; retrying later may work
	RateLimited              // the caller sent too many requests; retrying later will work
)

var kindNames = [...]string{
	Internal:     "internal",
	Invalid:      "invalid",
	NotFound:     "not_found",
	Conflict:     "conflict",
	Unauthorized: "unauthorized",
	Forbidden:    "forbidden",
	Unavailable:  "unavailable",
	RateLimited:  "rate_limited",
}

var kindStatus = [...]int{
	Internal:     http.StatusInternalServerError,
	Invalid:      http.StatusBadRequest,
	NotFound:     http.StatusNotFound,
	Conflict:     http.StatusConflict,
	Unauthorized: http.StatusUnauthorized,
	Forbidden:    http.StatusForbidden,
	Unavailable:  http.StatusServiceUnavailable,
	RateLimited:  http.StatusTooManyRequests,
}

// String returns the kind in snake_case, for example "not_found".
// It is stable and safe to send to clients as an error code.
func (k Kind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return kindNames[Internal]
}

// Error makes Kind usable as an errors.Is target.
func (k Kind) Error() string { return k.String() }

// HTTPStatus returns the HTTP status code for the kind.
func (k Kind) HTTPStatus() int {
	if int(k) < len(kindStatus) {
		return kindStatus[k]
	}
	return http.StatusInternalServerError
}

// Error is an error with a kind and a message that is safe to show to clients.
type Error struct {
	Kind Kind
	// Msg is shown to clients, except for Internal errors.
	Msg string
	// Err is the cause. It is logged but never shown to clients.
	Err error
	// Fields says which input fields are wrong, for [Invalid] errors. It is
	// shown to clients. The validate package fills it.
	Fields []Field
}

// Field is one wrong input field.
type Field struct {
	// Name is the path the client knows, for example "items[1].sku".
	Name string `json:"field"`
	// Message says what is wrong, for example "is required".
	Message string `json:"message"`
}

// Error returns "msg: cause", or only one of them if the other is empty.
func (e *Error) Error() string {
	switch {
	case e.Err == nil && e.Msg == "":
		return e.Kind.String()
	case e.Err == nil:
		return e.Msg
	case e.Msg == "":
		return e.Err.Error()
	}
	return e.Msg + ": " + e.Err.Error()
}

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.Err }

// Is reports whether target is the same Kind as e.
func (e *Error) Is(target error) bool {
	k, ok := target.(Kind)
	return ok && k == e.Kind
}

// New returns an error of the given kind with a client-safe message.
func New(kind Kind, msg string) error {
	return &Error{Kind: kind, Msg: msg}
}

// Newf is [New] with a format string. It does not wrap: use [Wrap] to keep a cause.
func Newf(kind Kind, format string, args ...any) error {
	return &Error{Kind: kind, Msg: fmt.Sprintf(format, args...)}
}

// Wrap gives err a kind and a client-safe message. It returns nil if err is nil.
func Wrap(err error, kind Kind, msg string) error {
	if err == nil {
		return nil
	}
	return &Error{Kind: kind, Msg: msg, Err: err}
}

// KindOf returns the kind of the first [*Error] in err's chain.
//
// Errors without a kind are [Internal], except context.DeadlineExceeded which
// is [Unavailable]. KindOf(nil) is Internal; check for nil first.
func KindOf(err error) Kind {
	if e, ok := asError(err); ok {
		return e.Kind
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return Unavailable
	}
	return Internal
}

// HTTPStatus returns the HTTP status code for err's kind.
func HTTPStatus(err error) int { return KindOf(err).HTTPStatus() }

// Message returns the client-safe message of err: the Msg of its first
// [*Error], or a generic text for the kind. Internal errors always return
// "internal error", so causes never leak to clients.
func Message(err error) string {
	k := KindOf(err)
	if k == Internal {
		return "internal error"
	}
	if e, ok := asError(err); ok && e.Msg != "" {
		return e.Msg
	}
	return k.String()
}

// Fields returns the wrong input fields of the first [*Error] in err's
// chain, or nil. Internal errors never have fields, so nothing leaks.
func Fields(err error) []Field {
	if e, ok := asError(err); ok && e.Kind != Internal {
		return e.Fields
	}
	return nil
}

func asError(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}
