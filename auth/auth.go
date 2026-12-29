// Package auth holds who is calling: the [Verifier] port that checks a
// token, and the [Claims] it finds, carried in the context.
//
//	verifier := jwt.New(...)                      // module auth/jwt
//	h := httpx.Chain(api, httpx.Authenticate(verifier))
//
//	claims, ok := auth.FromContext(ctx)           // in handlers
//	if !ok || !claims.HasScope("orders:write") { ... }
package auth

import (
	"context"
	"slices"
	"strings"
	"time"
)

// Claims is what a verified token says about the caller.
type Claims struct {
	Subject   string // who: the user or service id
	Issuer    string // who made the token
	Audience  []string
	ExpiresAt time.Time
	Scopes    []string       // from the "scope" (or "scp") claim
	Extra     map[string]any // all claims, as decoded from the token
}

// HasScope reports whether the token carries the scope.
func (c Claims) HasScope(scope string) bool { return slices.Contains(c.Scopes, scope) }

// Verifier checks a token and returns its claims.
type Verifier interface {
	// Verify returns an errs.Unauthorized error if the token is not good
	// (bad signature, expired, wrong audience), and another kind if it
	// could not be checked, for example errs.Unavailable when the keys
	// cannot be loaded.
	Verify(ctx context.Context, token string) (Claims, error)
}

type ctxKey struct{}

// WithClaims stores c in the context. The middleware does this; tests can
// too.
func WithClaims(ctx context.Context, c Claims) context.Context {
	return context.WithValue(ctx, ctxKey{}, c)
}

// FromContext returns the claims of the caller, and false if there are none.
func FromContext(ctx context.Context) (Claims, bool) {
	c, ok := ctx.Value(ctxKey{}).(Claims)
	return c, ok
}

// BearerToken returns the token of an Authorization header value
// ("Bearer <token>"), and false if it is something else.
func BearerToken(header string) (string, bool) {
	scheme, token, ok := strings.Cut(header, " ")
	token = strings.TrimSpace(token)
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return "", false
	}
	return token, true
}
