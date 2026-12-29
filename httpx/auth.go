package httpx

import (
	"net/http"

	"github.com/AndreeJait/go-corekit/auth"
	"github.com/AndreeJait/go-corekit/errs"
)

// Authenticate lets only requests with a good bearer token through, and
// puts its claims in the context ([auth.FromContext]). Others get 401 with
// a WWW-Authenticate header. What the caller may do is for the handler to
// decide.
func Authenticate(v auth.Verifier) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := auth.BearerToken(r.Header.Get("Authorization"))
			if !ok {
				w.Header().Set("WWW-Authenticate", "Bearer")
				WriteError(w, r, errs.New(errs.Unauthorized, "missing bearer token"))
				return
			}
			claims, err := v.Verify(r.Context(), token)
			if err != nil {
				if errs.KindOf(err) == errs.Unauthorized {
					w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
				}
				WriteError(w, r, err)
				return
			}
			next.ServeHTTP(w, r.WithContext(auth.WithClaims(r.Context(), claims)))
		})
	}
}
