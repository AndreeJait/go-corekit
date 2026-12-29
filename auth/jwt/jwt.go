// Package jwt is an [auth.Verifier] for JSON Web Tokens signed by an
// identity provider (Keycloak, Auth0, Entra ID, Google, …), with
// golang-jwt/jwt v5.
//
//	v, err := jwt.New(jwt.Config{
//		Issuer:   "https://id.example.com/",
//		Audience: "orders-api",
//		JWKSURL:  "https://id.example.com/.well-known/jwks.json",
//	})
//	h := httpx.Chain(api, httpx.Authenticate(v))
//
// A token must be signed with one of the provider's public keys, come from
// Issuer, be meant for Audience, and not be expired. Only public-key
// signatures are accepted (RS, PS and ES 256 to 512, and EdDSA), and a key
// works only with its own kind of signature, so a token cannot choose how it
// is checked.
//
// The keys are loaded at the first token and kept. They are loaded again
// when a token names a key that is not known (the provider changed its
// keys), at most once per MinRefresh, and when they are older than MaxAge.
// If the provider cannot be reached, the keys already loaded stay in use.
package jwt

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	gojwt "github.com/golang-jwt/jwt/v5"

	"github.com/AndreeJait/go-corekit/auth"
	"github.com/AndreeJait/go-corekit/errs"
)

var _ auth.Verifier = (*Verifier)(nil)

// Defaults for the zero fields of [Config].
const (
	DefaultLeeway     = 30 * time.Second
	DefaultMaxAge     = time.Hour
	DefaultMinRefresh = 10 * time.Second
	DefaultTimeout    = 5 * time.Second
)

// Config says which tokens are good. Issuer, Audience and JWKSURL are
// required.
type Config struct {
	// Issuer must equal the "iss" claim, to the letter.
	Issuer string
	// Audience must be in the "aud" claim. Without this check, a token made
	// for another service of the same provider would work here.
	Audience string
	// JWKSURL is where the provider publishes its public keys: "jwks_uri"
	// in its /.well-known/openid-configuration.
	JWKSURL string
	// Leeway is the clock difference allowed for exp and nbf.
	Leeway time.Duration
	// MaxAge is how long loaded keys are used before they are loaded again.
	// A key the provider removed stops working after this time.
	MaxAge time.Duration
	// MinRefresh is the shortest time between two loads, so tokens with
	// made-up key ids cannot make the service flood the provider.
	MinRefresh time.Duration
	// Client loads the keys. Default: a client with a 5 second timeout.
	Client *http.Client
}

// Verifier is an [auth.Verifier] for JWTs. It is safe for concurrent use.
// Create it with [New].
type Verifier struct {
	keys   *keySet
	parser *gojwt.Parser
}

// New returns a Verifier. It does not load the keys yet, so the service can
// start while the provider is down.
func New(c Config) (*Verifier, error) {
	if c.Issuer == "" || c.Audience == "" {
		return nil, errors.New("jwt: Issuer and Audience are required")
	}
	if u, err := url.Parse(c.JWKSURL); err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return nil, fmt.Errorf("jwt: JWKSURL %q is not an http(s) URL", c.JWKSURL)
	}
	if c.Leeway == 0 {
		c.Leeway = DefaultLeeway
	}
	if c.MaxAge == 0 {
		c.MaxAge = DefaultMaxAge
	}
	if c.MinRefresh == 0 {
		c.MinRefresh = DefaultMinRefresh
	}
	if c.Client == nil {
		c.Client = &http.Client{Timeout: DefaultTimeout}
	}
	return &Verifier{
		keys: &keySet{url: c.JWKSURL, client: c.Client, maxAge: c.MaxAge, minRefresh: c.MinRefresh},
		parser: gojwt.NewParser(
			gojwt.WithIssuer(c.Issuer),
			gojwt.WithAudience(c.Audience),
			gojwt.WithExpirationRequired(),
			gojwt.WithLeeway(c.Leeway),
			gojwt.WithValidMethods([]string{
				"RS256", "RS384", "RS512", "PS256", "PS384", "PS512", "ES256", "ES384", "ES512", "EdDSA",
			}),
		),
	}, nil
}

// Verify implements [auth.Verifier]. A token that is not good gives an
// [errs.Unauthorized] error that says only whether it expired; the reason is
// in the error chain. If there are no keys to check it with because the
// provider cannot be reached, the error is [errs.Unavailable].
func (v *Verifier) Verify(ctx context.Context, token string) (auth.Claims, error) {
	claims := gojwt.MapClaims{}
	_, err := v.parser.ParseWithClaims(token, claims, func(t *gojwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return v.keys.get(ctx, kid, t.Method.Alg())
	})
	var load *loadError
	switch {
	case errors.As(err, &load):
		return auth.Claims{}, errs.Wrap(err, errs.Unavailable, "cannot check the token, try again later")
	case errors.Is(err, gojwt.ErrTokenExpired):
		return auth.Claims{}, errs.Wrap(err, errs.Unauthorized, "token has expired")
	case err != nil:
		return auth.Claims{}, errs.Wrap(err, errs.Unauthorized, "token is not valid")
	}
	out := auth.Claims{Scopes: scopes(claims), Extra: claims}
	out.Subject, _ = claims.GetSubject()
	out.Issuer, _ = claims.GetIssuer()
	out.Audience, _ = claims.GetAudience()
	if exp, _ := claims.GetExpirationTime(); exp != nil {
		out.ExpiresAt = exp.Time
	}
	return out, nil
}

// scopes reads "scope" (a string with spaces, RFC 8693) or "scp" (a string
// or a list, used by some providers).
func scopes(c gojwt.MapClaims) []string {
	for _, name := range []string{"scope", "scp"} {
		switch v := c[name].(type) {
		case string:
			return strings.Fields(v)
		case []any:
			var out []string
			for _, s := range v {
				if s, ok := s.(string); ok {
					out = append(out, s)
				}
			}
			return out
		}
	}
	return nil
}
