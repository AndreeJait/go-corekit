package connect

import (
	"context"
	"errors"

	connectrpc "connectrpc.com/connect"

	"github.com/AndreeJait/go-corekit/errs"
)

// kindCode maps errs kinds to RPC codes.
var kindCode = map[errs.Kind]connectrpc.Code{
	errs.Internal:     connectrpc.CodeInternal,
	errs.Invalid:      connectrpc.CodeInvalidArgument,
	errs.NotFound:     connectrpc.CodeNotFound,
	errs.Conflict:     connectrpc.CodeAlreadyExists,
	errs.Unauthorized: connectrpc.CodeUnauthenticated,
	errs.Forbidden:    connectrpc.CodePermissionDenied,
	errs.Unavailable:  connectrpc.CodeUnavailable,
}

// codeKind maps RPC codes to errs kinds. Codes not listed are Internal.
var codeKind = map[connectrpc.Code]errs.Kind{
	connectrpc.CodeInvalidArgument:    errs.Invalid,
	connectrpc.CodeOutOfRange:         errs.Invalid,
	connectrpc.CodeNotFound:           errs.NotFound,
	connectrpc.CodeAlreadyExists:      errs.Conflict,
	connectrpc.CodeAborted:            errs.Conflict,
	connectrpc.CodeFailedPrecondition: errs.Conflict,
	connectrpc.CodeUnauthenticated:    errs.Unauthorized,
	connectrpc.CodePermissionDenied:   errs.Forbidden,
	connectrpc.CodeUnavailable:        errs.Unavailable,
	connectrpc.CodeDeadlineExceeded:   errs.Unavailable,
	connectrpc.CodeResourceExhausted:  errs.Unavailable,
}

// Code returns the RPC code for err, the way [ToConnectError] picks it.
func Code(err error) connectrpc.Code {
	var kinded *errs.Error
	var ce *connectrpc.Error
	switch {
	case err == nil:
		return 0
	case errors.As(err, &kinded):
		return kindCode[kinded.Kind]
	case errors.As(err, &ce):
		return ce.Code()
	case errors.Is(err, context.DeadlineExceeded):
		return connectrpc.CodeDeadlineExceeded
	case errors.Is(err, context.Canceled):
		return connectrpc.CodeCanceled
	}
	return connectrpc.CodeInternal
}

// ToConnectError turns an error from the service layer into a
// *connect.Error for the client:
//
//   - an errs kind becomes its code (NotFound → not_found, Invalid →
//     invalid_argument, Conflict → already_exists, Unauthorized →
//     unauthenticated, Forbidden → permission_denied, Unavailable →
//     unavailable) with the errs client-safe message;
//   - a *connect.Error without an errs kind is kept as it is;
//   - context deadline and cancel become deadline_exceeded and canceled;
//   - anything else is internal, with the message "internal error", so
//     causes never leak.
//
// ToConnectError(nil) is nil. [Errors] applies it to every handler.
func ToConnectError(err error) error {
	if err == nil {
		return nil
	}
	var kinded *errs.Error
	var ce *connectrpc.Error
	if !errors.As(err, &kinded) && errors.As(err, &ce) {
		return ce
	}
	code := Code(err)
	if code == connectrpc.CodeDeadlineExceeded || code == connectrpc.CodeCanceled {
		return connectrpc.NewError(code, errors.New(code.String())) // the cause text stays on the server
	}
	return connectrpc.NewError(code, errors.New(errs.Message(err)))
}

// FromConnectError turns an error from a connect client into an errs
// error, so adapters can hand it to the service layer: the code becomes a
// kind (see the package's mapping; unknown codes are Internal) and the
// server's message becomes the client-safe message. The *connect.Error
// stays in the chain for errors.As. Errors that are not *connect.Error are
// returned as they are; FromConnectError(nil) is nil.
func FromConnectError(err error) error {
	var ce *connectrpc.Error
	if err == nil || !errors.As(err, &ce) {
		return err
	}
	kind, ok := codeKind[ce.Code()]
	if !ok {
		kind = errs.Internal
	}
	return errs.Wrap(err, kind, ce.Message())
}
