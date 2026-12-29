package httpx

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// CORSConfig says which web pages on other origins may call the API.
type CORSConfig struct {
	// AllowedOrigins are exact origins, like "https://app.example.com".
	// "*" allows every origin and cannot be combined with AllowCredentials.
	AllowedOrigins []string
	// AllowedMethods defaults to GET, HEAD, POST, PUT, PATCH and DELETE.
	AllowedMethods []string
	// AllowedHeaders are the request headers pages may send. Default:
	// Content-Type, Authorization, Idempotency-Key and X-Request-ID.
	AllowedHeaders []string
	// ExposedHeaders are the response headers pages may read. Default:
	// X-Request-ID, X-Trace-ID, Retry-After and Location.
	ExposedHeaders []string
	// AllowCredentials lets pages send cookies and HTTP authentication.
	AllowCredentials bool
	// MaxAge is how long browsers may keep a preflight answer. Default 10
	// minutes.
	MaxAge time.Duration
}

// CORS lets web pages on the allowed origins call the API. It answers
// preflight requests itself: 204 if the origin, method and headers are
// allowed, else 403. Put it outside authentication and rate limits, because
// browsers send preflights without credentials.
//
// CORS only tells browsers what a page may read. It does not protect the
// API: requests from other origins still reach the handler.
//
// It panics if an origin is not of the form scheme://host[:port], or if
// "*" is combined with AllowCredentials.
func CORS(c CORSConfig) Middleware {
	if c.AllowedMethods == nil {
		c.AllowedMethods = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"}
	}
	if c.AllowedHeaders == nil {
		c.AllowedHeaders = []string{"Content-Type", "Authorization", "Idempotency-Key", RequestIDHeader}
	}
	if c.ExposedHeaders == nil {
		c.ExposedHeaders = []string{RequestIDHeader, TraceIDHeader, "Retry-After", "Location"}
	}
	if c.MaxAge == 0 {
		c.MaxAge = 10 * time.Minute
	}
	all := slices.Contains(c.AllowedOrigins, "*")
	if all && c.AllowCredentials {
		panic(`httpx: CORS: origin "*" cannot be used with AllowCredentials`)
	}
	for _, o := range c.AllowedOrigins {
		scheme, host, ok := strings.Cut(o, "://")
		if o != "*" && (!ok || scheme == "" || host == "" || strings.ContainsAny(host, "/*")) {
			panic("httpx: CORS: bad origin " + strconv.Quote(o) + ", want scheme://host[:port]")
		}
	}
	methods := strings.Join(c.AllowedMethods, ", ")
	headers := strings.Join(c.AllowedHeaders, ", ")
	exposed := strings.Join(c.ExposedHeaders, ", ")
	maxAge := strconv.Itoa(int(c.MaxAge.Seconds()))

	allowOrigin := func(h http.Header, origin string) bool {
		if all {
			h.Set("Access-Control-Allow-Origin", "*")
			return true
		}
		// The answer depends on the origin, so caches must not mix them up.
		h.Add("Vary", "Origin")
		if !slices.ContainsFunc(c.AllowedOrigins, func(o string) bool { return strings.EqualFold(o, origin) }) {
			return false
		}
		h.Set("Access-Control-Allow-Origin", origin)
		if c.AllowCredentials {
			h.Set("Access-Control-Allow-Credentials", "true")
		}
		return true
	}
	headersAllowed := func(list string) bool {
		for name := range strings.SplitSeq(list, ",") {
			name = strings.TrimSpace(name)
			if name != "" && !slices.ContainsFunc(c.AllowedHeaders, func(a string) bool { return strings.EqualFold(a, name) }) {
				return false
			}
		}
		return true
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin, h := r.Header.Get("Origin"), w.Header()
			method := r.Header.Get("Access-Control-Request-Method")
			if r.Method == http.MethodOptions && origin != "" && method != "" {
				ok := allowOrigin(h, origin) && slices.Contains(c.AllowedMethods, method) &&
					headersAllowed(strings.Join(r.Header.Values("Access-Control-Request-Headers"), ","))
				if !ok {
					h.Del("Access-Control-Allow-Origin")
					h.Del("Access-Control-Allow-Credentials")
					w.WriteHeader(http.StatusForbidden)
					return
				}
				h.Set("Access-Control-Allow-Methods", methods)
				h.Set("Access-Control-Allow-Headers", headers)
				h.Set("Access-Control-Max-Age", maxAge)
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if allowOrigin(h, origin) && origin != "" {
				h.Set("Access-Control-Expose-Headers", exposed)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// SecureHeaders sets headers that make browsers stricter:
//
//   - X-Content-Type-Options: nosniff
//   - X-Frame-Options: DENY (no embedding in frames)
//   - Referrer-Policy: no-referrer
//   - Strict-Transport-Security for a year, if the request came over TLS
//     (directly, or X-Forwarded-Proto from the proxy says https)
//
// They are set before the handler runs, so a handler can change them.
func SecureHeaders() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Referrer-Policy", "no-referrer")
			// A faked X-Forwarded-Proto is harmless: browsers ignore the
			// header on plain HTTP.
			if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
				h.Set("Strict-Transport-Security", "max-age=31536000")
			}
			next.ServeHTTP(w, r)
		})
	}
}
