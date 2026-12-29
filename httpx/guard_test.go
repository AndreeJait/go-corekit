package httpx_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/auth"
	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/httpx"
	"github.com/AndreeJait/go-corekit/ratelimit"
	"github.com/AndreeJait/go-corekit/ratelimit/memory"
	"github.com/AndreeJait/go-corekit/validate"
)

func TestWriteErrorFields(t *testing.T) {
	var v validate.Validator
	v.Check("sku", validate.Required(""))
	w := httptest.NewRecorder()
	httpx.WriteError(w, httptest.NewRequest("GET", "/", nil), fmt.Errorf("create: %w", v.Err()))
	want := `{"error":{"code":"invalid","message":"sku is required","fields":[{"field":"sku","message":"is required"}]}}`
	if w.Code != 400 || strings.TrimSpace(w.Body.String()) != want {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestRateLimit(t *testing.T) {
	h := httpx.RateLimit(memory.New(ratelimit.Limit{Rate: 2, Per: time.Minute}))(okHandler)
	w := do(h, "GET", nil)
	if w.Code != 200 || w.Header().Get("RateLimit-Limit") != "2" || w.Header().Get("RateLimit-Remaining") != "1" ||
		w.Header().Get("RateLimit-Reset") != "30" || w.Header().Get("Retry-After") != "" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	do(h, "GET", nil)
	w = do(h, "GET", nil)
	var body httpx.ErrorBody
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if w.Code != 429 || body.Error.Code != "rate_limited" || w.Header().Get("Retry-After") != "30" {
		t.Fatalf("%d %s %v", w.Code, w.Body, w.Header())
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "198.51.100.9:1"
	other := httptest.NewRecorder()
	h.ServeHTTP(other, r)
	if other.Code != 200 {
		t.Fatal("another client is limited too")
	}
}

func TestRateLimitBy(t *testing.T) {
	byKey := httpx.RateLimitBy(func(r *http.Request) string { return r.Header.Get("X-API-Key") })
	h := httpx.RateLimit(memory.New(ratelimit.PerMinute(1)), byKey)(okHandler)
	for i, c := range []struct {
		key    string
		status int
	}{{"a", 200}, {"a", 429}, {"b", 200}, {"", 200}, {"", 200}} {
		if w := do(h, "GET", map[string]string{"X-API-Key": c.key}); w.Code != c.status {
			t.Errorf("request %d (%q): %d, want %d", i, c.key, w.Code, c.status)
		}
	}
}

type brokenLimiter struct{}

func (brokenLimiter) Allow(context.Context, string) (ratelimit.Result, error) {
	return ratelimit.Result{}, errors.New("redis down")
}

func TestRateLimiterFailure(t *testing.T) {
	if w := do(httpx.RateLimit(brokenLimiter{})(okHandler), "GET", nil); w.Code != 200 {
		t.Fatalf("fail open: %d", w.Code)
	}
	w := do(httpx.RateLimit(brokenLimiter{}, httpx.RateLimitFailClosed())(okHandler), "GET", nil)
	if w.Code != 503 || strings.Contains(w.Body.String(), "redis") {
		t.Fatalf("fail closed: %d %s", w.Code, w.Body)
	}
}

func TestClientIP(t *testing.T) {
	proxies := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	cases := []struct {
		name, remote, forwarded string
		trusted                 []netip.Prefix
		want                    string
	}{
		{"direct", "203.0.113.7:1234", "", nil, "203.0.113.7"},
		{"header ignored without trusted proxies", "203.0.113.7:1", "1.1.1.1", nil, "203.0.113.7"},
		{"header ignored from a stranger", "203.0.113.7:1", "1.1.1.1", proxies, "203.0.113.7"},
		{"behind a proxy", "10.0.0.1:1", "203.0.113.7", proxies, "203.0.113.7"},
		{"client faked the first hop", "10.0.0.1:1", "1.1.1.1, 203.0.113.7", proxies, "203.0.113.7"},
		{"two proxies", "10.0.0.1:1", "203.0.113.7, 10.0.0.2", proxies, "203.0.113.7"},
		{"garbage", "10.0.0.1:1", "1.1.1.1, <script>", proxies, "10.0.0.1"},
		{"proxy without header", "10.0.0.1:1", "", proxies, "10.0.0.1"},
		{"ipv6 network", "[2001:db8:1:2:3:4:5:6]:1", "", nil, "2001:db8:1:2::/64"},
		{"ipv4 in ipv6", "[::ffff:203.0.113.7]:1", "", nil, "203.0.113.7"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.forwarded != "" {
			r.Header.Set("X-Forwarded-For", c.forwarded)
		}
		if got := httpx.ClientIP(c.trusted...)(r); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

type fakeVerifier struct{}

func (fakeVerifier) Verify(_ context.Context, token string) (auth.Claims, error) {
	switch token {
	case "good":
		return auth.Claims{Subject: "ann", Scopes: []string{"orders:read"}}, nil
	case "nokeys":
		return auth.Claims{}, errs.New(errs.Unavailable, "cannot check the token")
	}
	return auth.Claims{}, errs.New(errs.Unauthorized, "token is not valid")
}

func TestAuthenticate(t *testing.T) {
	h := httpx.Authenticate(fakeVerifier{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, ok := auth.FromContext(r.Context())
		_, _ = fmt.Fprintf(w, "%v %v %v %v", c.Subject, ok, c.HasScope("orders:read"), c.HasScope("orders:write"))
	}))
	cases := []struct {
		header    string
		status    int
		challenge string
		body      string
	}{
		{"Bearer good", 200, "", "ann true true false"},
		{"bearer good", 200, "", "ann true true false"},
		{"", 401, "Bearer", ""},
		{"Basic good", 401, "Bearer", ""},
		{"Bearer ", 401, "Bearer", ""},
		{"Bearer bad", 401, `Bearer error="invalid_token"`, ""},
		{"Bearer nokeys", 503, "", ""},
	}
	for _, c := range cases {
		w := do(h, "GET", map[string]string{"Authorization": c.header})
		if w.Code != c.status || w.Header().Get("WWW-Authenticate") != c.challenge || c.body != "" && w.Body.String() != c.body {
			t.Errorf("%q: %d %q %q", c.header, w.Code, w.Header().Get("WWW-Authenticate"), w.Body)
		}
	}
	if _, ok := auth.FromContext(t.Context()); ok {
		t.Error("claims in an empty context")
	}
}
