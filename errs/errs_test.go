package errs_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/AndreeJait/go-corekit/errs"
)

func TestKindStatus(t *testing.T) {
	tests := []struct {
		kind   errs.Kind
		name   string
		status int
	}{
		{errs.Internal, "internal", http.StatusInternalServerError},
		{errs.Invalid, "invalid", http.StatusBadRequest},
		{errs.NotFound, "not_found", http.StatusNotFound},
		{errs.Conflict, "conflict", http.StatusConflict},
		{errs.Unauthorized, "unauthorized", http.StatusUnauthorized},
		{errs.Forbidden, "forbidden", http.StatusForbidden},
		{errs.Unavailable, "unavailable", http.StatusServiceUnavailable},
		{errs.Kind(200), "internal", http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := errs.New(tt.kind, "msg")
			if got := errs.HTTPStatus(err); got != tt.status {
				t.Errorf("HTTPStatus = %d, want %d", got, tt.status)
			}
			if got := tt.kind.String(); got != tt.name {
				t.Errorf("String = %q, want %q", got, tt.name)
			}
			wrapped := fmt.Errorf("layer 2: %w", fmt.Errorf("layer 1: %w", err))
			if got := errs.KindOf(wrapped); got != tt.kind {
				t.Errorf("KindOf(wrapped) = %v, want %v", got, tt.kind)
			}
			if !errors.Is(wrapped, tt.kind) {
				t.Errorf("errors.Is(wrapped, %v) = false", tt.kind)
			}
		})
	}
}

func TestIsDoesNotMatchOtherKinds(t *testing.T) {
	err := errs.New(errs.NotFound, "x")
	if errors.Is(err, errs.Conflict) {
		t.Fatal("NotFound matched Conflict")
	}
}

func TestWrapKeepsCause(t *testing.T) {
	cause := errors.New("sql: no rows")
	err := errs.Wrap(cause, errs.NotFound, "order not found")
	if !errors.Is(err, cause) {
		t.Fatal("cause lost")
	}
	if got, want := err.Error(), "order not found: sql: no rows"; got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
	if errs.Wrap(nil, errs.NotFound, "x") != nil {
		t.Fatal("Wrap(nil) != nil")
	}
}

func TestOuterKindWins(t *testing.T) {
	inner := errs.New(errs.NotFound, "row missing")
	outer := errs.Wrap(inner, errs.Internal, "load failed")
	if got := errs.KindOf(outer); got != errs.Internal {
		t.Fatalf("KindOf = %v, want internal", got)
	}
}

func TestPlainErrors(t *testing.T) {
	if got := errs.KindOf(errors.New("boom")); got != errs.Internal {
		t.Errorf("plain error kind = %v", got)
	}
	err := fmt.Errorf("call: %w", context.DeadlineExceeded)
	if got := errs.KindOf(err); got != errs.Unavailable {
		t.Errorf("deadline kind = %v", got)
	}
}

func TestMessage(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{errs.New(errs.NotFound, "order 7 not found"), "order 7 not found"},
		{errs.Wrap(errors.New("secret dsn"), errs.Internal, "db down"), "internal error"},
		{errors.New("plain"), "internal error"},
		{&errs.Error{Kind: errs.Conflict}, "conflict"},
		{fmt.Errorf("ctx: %w", errs.New(errs.Invalid, "bad email")), "bad email"},
	}
	for _, tt := range tests {
		if got := errs.Message(tt.err); got != tt.want {
			t.Errorf("Message(%v) = %q, want %q", tt.err, got, tt.want)
		}
	}
}

func TestErrorString(t *testing.T) {
	tests := []struct {
		err  *errs.Error
		want string
	}{
		{&errs.Error{Kind: errs.NotFound}, "not_found"},
		{&errs.Error{Kind: errs.NotFound, Msg: "m"}, "m"},
		{&errs.Error{Kind: errs.NotFound, Err: errors.New("c")}, "c"},
		{&errs.Error{Kind: errs.NotFound, Msg: "m", Err: errors.New("c")}, "m: c"},
	}
	for _, tt := range tests {
		if got := tt.err.Error(); got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
}

func Example() {
	findOrder := func(id string) error {
		return errs.Newf(errs.NotFound, "order %s not found", id)
	}

	err := fmt.Errorf("get order: %w", findOrder("42"))

	fmt.Println(errors.Is(err, errs.NotFound))
	fmt.Println(errs.HTTPStatus(err))
	fmt.Println(errs.Message(err))
	// Output:
	// true
	// 404
	// order 42 not found
}
