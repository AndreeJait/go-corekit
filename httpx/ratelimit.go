package httpx

import (
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/ratelimit"
)

type rateLimit struct {
	key        func(*http.Request) string
	failClosed bool
}

// RateLimitOption configures [RateLimit].
type RateLimitOption func(*rateLimit)

// RateLimitBy counts requests by key(r) instead of by client IP, for
// example by user id or API key. Requests with an empty key are not limited.
func RateLimitBy(key func(r *http.Request) string) RateLimitOption {
	return func(c *rateLimit) { c.key = key }
}

// RateLimitFailClosed answers 503 when the limiter itself fails. By default
// the request goes through, so a Redis outage does not stop the service.
func RateLimitFailClosed() RateLimitOption { return func(c *rateLimit) { c.failClosed = true } }

// RateLimit refuses requests over the limit of l with 429
// ([errs.RateLimited]) and a Retry-After header. Requests are counted by
// client IP ([ClientIP] without trusted proxies) unless [RateLimitBy] says
// otherwise.
//
// Every answer has the headers RateLimit-Limit, RateLimit-Remaining and
// RateLimit-Reset (seconds until the full limit is available again).
// Limiter failures are logged with slog.Default().
func RateLimit(l ratelimit.Limiter, opts ...RateLimitOption) Middleware {
	c := rateLimit{key: ClientIP()}
	for _, o := range opts {
		o(&c)
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := c.key(r)
			if key == "" {
				next.ServeHTTP(w, r)
				return
			}
			res, err := l.Allow(r.Context(), key)
			if err != nil {
				slog.Default().ErrorContext(r.Context(), "rate limiter failed", "err", err, "fail_closed", c.failClosed)
				if c.failClosed {
					WriteError(w, r, errs.Wrap(err, errs.Unavailable, "try again later"))
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			h := w.Header()
			h.Set("RateLimit-Limit", strconv.Itoa(res.Limit))
			h.Set("RateLimit-Remaining", strconv.Itoa(res.Remaining))
			h.Set("RateLimit-Reset", seconds(res.ResetAfter))
			if !res.Allowed {
				h.Set("Retry-After", seconds(res.RetryAfter))
				WriteError(w, r, errs.New(errs.RateLimited, "too many requests"))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// seconds rounds up: a client that waits this long is not too early.
func seconds(d time.Duration) string {
	return strconv.Itoa(int(math.Ceil(d.Seconds())))
}

// ClientIP returns a function that gives the client's IP address, for
// [RateLimitBy] and logs. IPv6 addresses are cut to their /64 network,
// because one client usually has a whole /64.
//
// Behind a load balancer or reverse proxy, pass the networks of your
// proxies: the address is then the last one in X-Forwarded-For that is not
// a trusted proxy. Without trusted proxies the header is ignored, because
// clients can write anything in it.
func ClientIP(trustedProxies ...netip.Prefix) func(r *http.Request) string {
	trusted := func(ip netip.Addr) bool {
		for _, p := range trustedProxies {
			if p.Contains(ip) {
				return true
			}
		}
		return false
	}
	return func(r *http.Request) string {
		ap, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil {
			return r.RemoteAddr
		}
		ip := ap.Addr().Unmap()
		if trusted(ip) {
			hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
			for i := len(hops) - 1; i >= 0; i-- {
				hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
				if err != nil {
					break // not written by a trusted proxy
				}
				ip = hop.Unmap()
				if !trusted(ip) {
					break
				}
			}
		}
		if ip.Is6() {
			if p, err := ip.WithZone("").Prefix(64); err == nil {
				return p.String()
			}
		}
		return ip.String()
	}
}
