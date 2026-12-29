package httpx_test

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/AndreeJait/go-corekit/httpx"
)

var okHandler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

func do(h http.Handler, method string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/v1/orders", nil)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestCORSPreflight(t *testing.T) {
	h := httpx.CORS(httpx.CORSConfig{AllowedOrigins: []string{"https://app.example.com"}, AllowCredentials: true})(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("preflight reached the handler") }))
	cases := []struct {
		name, origin, method, headers string
		status                        int
	}{
		{"allowed", "https://app.example.com", "POST", "content-type, authorization", 204},
		{"no headers", "https://app.example.com", "DELETE", "", 204},
		{"other origin", "https://evil.example", "POST", "", 403},
		{"other scheme", "http://app.example.com", "POST", "", 403},
		{"suffix trick", "https://app.example.com.evil.example", "POST", "", 403},
		{"null origin", "null", "POST", "", 403},
		{"other method", "https://app.example.com", "TRACE", "", 403},
		{"other header", "https://app.example.com", "POST", "x-secret", 403},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hd := map[string]string{"Origin": c.origin, "Access-Control-Request-Method": c.method}
			if c.headers != "" {
				hd["Access-Control-Request-Headers"] = c.headers
			}
			w := do(h, http.MethodOptions, hd)
			if w.Code != c.status {
				t.Fatalf("status %d, want %d", w.Code, c.status)
			}
			got := w.Header().Get("Access-Control-Allow-Origin")
			if c.status == 204 && (got != c.origin || w.Header().Get("Access-Control-Allow-Credentials") != "true" ||
				w.Header().Get("Access-Control-Max-Age") != "600") {
				t.Fatalf("headers %v", w.Header())
			}
			if c.status == 403 && got != "" {
				t.Fatalf("refused preflight allows %q", got)
			}
			if !slices.Contains(w.Header().Values("Vary"), "Origin") {
				t.Fatal("no Vary: Origin")
			}
		})
	}
}

func TestCORSRequests(t *testing.T) {
	h := httpx.CORS(httpx.CORSConfig{AllowedOrigins: []string{"https://app.example.com"}})(okHandler)
	w := do(h, "GET", map[string]string{"Origin": "https://app.example.com"})
	if w.Code != 200 || w.Header().Get("Access-Control-Allow-Origin") != "https://app.example.com" ||
		w.Header().Get("Access-Control-Expose-Headers") == "" || w.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	// Refused origins and clients that are not browsers still get an answer,
	// without permission for the page to read it.
	for _, hd := range []map[string]string{{"Origin": "https://evil.example"}, {}} {
		if w := do(h, "GET", hd); w.Code != 200 || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("%v: %d %v", hd, w.Code, w.Header())
		}
	}
	// A plain OPTIONS request is not a preflight.
	if w := do(h, http.MethodOptions, nil); w.Code != 200 {
		t.Fatalf("OPTIONS: %d", w.Code)
	}
	open := httpx.CORS(httpx.CORSConfig{AllowedOrigins: []string{"*"}})(okHandler)
	if w := do(open, "GET", map[string]string{"Origin": "https://x.example"}); w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("%v", w.Header())
	}
}

func TestCORSBadConfigPanics(t *testing.T) {
	for _, c := range []httpx.CORSConfig{
		{AllowedOrigins: []string{"*"}, AllowCredentials: true},
		{AllowedOrigins: []string{"app.example.com"}},
		{AllowedOrigins: []string{"https://app.example.com/"}},
		{AllowedOrigins: []string{"https://*.example.com"}},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%+v did not panic", c)
				}
			}()
			httpx.CORS(c)
		}()
	}
}

func TestSecureHeaders(t *testing.T) {
	h := httpx.SecureHeaders()(okHandler)
	w := do(h, "GET", nil)
	for k, want := range map[string]string{
		"X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY",
		"Referrer-Policy": "no-referrer", "Strict-Transport-Security": "",
	} {
		if got := w.Header().Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if w := do(h, "GET", map[string]string{"X-Forwarded-Proto": "https"}); w.Header().Get("Strict-Transport-Security") == "" {
		t.Error("no HSTS behind a TLS proxy")
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.TLS = &tls.ConnectionState{}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Header().Get("Strict-Transport-Security") == "" {
		t.Error("no HSTS on TLS")
	}
}
