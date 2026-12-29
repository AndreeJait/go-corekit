package jwt_test

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gojwt "github.com/golang-jwt/jwt/v5"

	"github.com/AndreeJait/go-corekit/auth"
	"github.com/AndreeJait/go-corekit/auth/jwt"
	"github.com/AndreeJait/go-corekit/errs"
	"github.com/AndreeJait/go-corekit/httpx"
)

const issuer, audience = "https://id.example.com/", "orders-api"

// provider is an identity provider with a JWKS endpoint.
type provider struct {
	*httptest.Server
	mu    sync.Mutex
	keys  map[string]crypto.Signer
	down  bool
	loads atomic.Int32
}

func newProvider(t testing.TB, keys map[string]crypto.Signer) *provider {
	p := &provider{keys: keys}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.loads.Add(1)
		if p.down {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		list := []map[string]string{{"kty": "oct", "kid": "ignored", "k": "AAAA"}}
		for kid, k := range p.keys {
			list = append(list, jwk(kid, k.Public()))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": list})
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *provider) set(keys map[string]crypto.Signer, down bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.keys, p.down = keys, down
}

func jwk(kid string, pub crypto.PublicKey) map[string]string {
	b64 := base64.RawURLEncoding.EncodeToString
	switch k := pub.(type) {
	case *rsa.PublicKey:
		return map[string]string{"kty": "RSA", "kid": kid, "use": "sig", "alg": "RS256", "n": b64(k.N.Bytes()), "e": b64(big.NewInt(int64(k.E)).Bytes())}
	case *ecdsa.PublicKey:
		raw, _ := k.Bytes()
		return map[string]string{"kty": "EC", "kid": kid, "crv": "P-256", "x": b64(raw[1:33]), "y": b64(raw[33:])}
	case ed25519.PublicKey:
		return map[string]string{"kty": "OKP", "kid": kid, "crv": "Ed25519", "x": b64(k)}
	}
	panic("key type")
}

func rsaKey(t testing.TB) *rsa.PrivateKey {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func claims(change ...func(gojwt.MapClaims)) gojwt.MapClaims {
	c := gojwt.MapClaims{
		"iss": issuer, "aud": []string{audience, "other"}, "sub": "ann",
		"exp": time.Now().Add(time.Hour).Unix(), "scope": "orders:read orders:write", "tenant": "t1",
	}
	for _, f := range change {
		f(c)
	}
	return c
}

func set(name string, v any) func(gojwt.MapClaims) { return func(c gojwt.MapClaims) { c[name] = v } }
func del(name string) func(gojwt.MapClaims)        { return func(c gojwt.MapClaims) { delete(c, name) } }

func sign(t testing.TB, m gojwt.SigningMethod, kid string, key any, c gojwt.MapClaims) string {
	t.Helper()
	tok := gojwt.NewWithClaims(m, c)
	if kid != "" {
		tok.Header["kid"] = kid
	}
	s, err := tok.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newVerifier(t testing.TB, url string, change ...func(*jwt.Config)) *jwt.Verifier {
	t.Helper()
	c := jwt.Config{Issuer: issuer, Audience: audience, JWKSURL: url}
	for _, f := range change {
		f(&c)
	}
	v, err := jwt.New(c)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestValid(t *testing.T) {
	r := rsaKey(t)
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	_, ed, _ := ed25519.GenerateKey(rand.Reader)
	p := newProvider(t, map[string]crypto.Signer{"r": r, "ec": ec, "ed": ed})
	v := newVerifier(t, p.URL)
	for name, tok := range map[string]string{
		"RS256": sign(t, gojwt.SigningMethodRS256, "r", r, claims()),
		"ES256": sign(t, gojwt.SigningMethodES256, "ec", ec, claims()),
		"EdDSA": sign(t, gojwt.SigningMethodEdDSA, "ed", ed, claims()),
	} {
		c, err := v.Verify(t.Context(), tok)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if c.Subject != "ann" || c.Issuer != issuer || !slices.Contains(c.Audience, audience) ||
			!c.HasScope("orders:write") || c.HasScope("orders") || c.Extra["tenant"] != "t1" || time.Until(c.ExpiresAt) < 59*time.Minute {
			t.Fatalf("%s: %+v", name, c)
		}
	}
	if n := p.loads.Load(); n != 1 {
		t.Fatalf("keys loaded %d times, want once", n)
	}
}

func TestRefused(t *testing.T) {
	r, stranger := rsaKey(t), rsaKey(t)
	p := newProvider(t, map[string]crypto.Signer{"r": r})
	v := newVerifier(t, p.URL)
	rs := gojwt.SigningMethodRS256
	good := sign(t, rs, "r", r, claims())
	publicDER := []byte(jwk("r", r.Public())["n"])
	cases := map[string]string{
		"expired":                  sign(t, rs, "r", r, claims(set("exp", time.Now().Add(-time.Minute).Unix()))),
		"no expiry":                sign(t, rs, "r", r, claims(del("exp"))),
		"not yet valid":            sign(t, rs, "r", r, claims(set("nbf", time.Now().Add(time.Hour).Unix()))),
		"wrong audience":           sign(t, rs, "r", r, claims(set("aud", "billing-api"))),
		"no audience":              sign(t, rs, "r", r, claims(del("aud"))),
		"wrong issuer":             sign(t, rs, "r", r, claims(set("iss", "https://evil.example/"))),
		"no issuer":                sign(t, rs, "r", r, claims(del("iss"))),
		"other key, same id":       sign(t, rs, "r", stranger, claims()),
		"unknown key id":           sign(t, rs, "x", r, claims()),
		"alg none":                 sign(t, gojwt.SigningMethodNone, "r", gojwt.UnsafeAllowNoneSignatureType, claims()),
		"HMAC with public key":     sign(t, gojwt.SigningMethodHS256, "r", publicDER, claims()),
		"alg other than the key's": sign(t, gojwt.SigningMethodPS256, "r", r, claims()),
		"changed signature":        good[:len(good)-6] + "AAAAAA",
		"garbage":                  "a.b.c",
		"empty":                    "",
	}
	for name, tok := range cases {
		_, err := v.Verify(t.Context(), tok)
		if errs.KindOf(err) != errs.Unauthorized {
			t.Errorf("%s: %v (kind %v)", name, err, errs.KindOf(err))
		}
		want := "token is not valid"
		if name == "expired" {
			want = "token has expired"
		}
		if errs.Message(err) != want {
			t.Errorf("%s: message %q", name, errs.Message(err))
		}
	}
	if _, err := v.Verify(t.Context(), good); err != nil {
		t.Fatalf("the good token: %v", err)
	}
}

func TestRotatedKey(t *testing.T) {
	old, next := rsaKey(t), rsaKey(t)
	p := newProvider(t, map[string]crypto.Signer{"old": old})
	v := newVerifier(t, p.URL, func(c *jwt.Config) { c.MinRefresh = 50 * time.Millisecond })
	oldTok := sign(t, gojwt.SigningMethodRS256, "old", old, claims())
	newTok := sign(t, gojwt.SigningMethodRS256, "new", next, claims())
	if _, err := v.Verify(t.Context(), oldTok); err != nil {
		t.Fatal(err)
	}
	p.set(map[string]crypto.Signer{"new": next}, false)
	time.Sleep(60 * time.Millisecond)
	if _, err := v.Verify(t.Context(), newTok); err != nil {
		t.Fatalf("new key: %v", err)
	}
	if _, err := v.Verify(t.Context(), oldTok); errs.KindOf(err) != errs.Unauthorized {
		t.Fatalf("removed key: %v", err)
	}
}

func TestUnknownKeysDoNotFloodProvider(t *testing.T) {
	r := rsaKey(t)
	p := newProvider(t, map[string]crypto.Signer{"r": r})
	v := newVerifier(t, p.URL)
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() {
			_, err := v.Verify(t.Context(), sign(t, gojwt.SigningMethodRS256, fmt.Sprint("fake", i), r, claims()))
			if errs.KindOf(err) != errs.Unauthorized {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := p.loads.Load(); n != 1 {
		t.Fatalf("%d loads for 50 made-up key ids, want 1", n)
	}
}

func TestProviderDown(t *testing.T) {
	r := rsaKey(t)
	keys := map[string]crypto.Signer{"r": r}
	p := newProvider(t, keys)
	p.set(keys, true)
	tok := sign(t, gojwt.SigningMethodRS256, "r", r, claims())
	v := newVerifier(t, p.URL, func(c *jwt.Config) { c.MinRefresh, c.MaxAge = time.Millisecond, 20*time.Millisecond })
	if _, err := v.Verify(t.Context(), tok); errs.KindOf(err) != errs.Unavailable {
		t.Fatalf("no keys yet: %v", err)
	}
	p.set(keys, false)
	time.Sleep(5 * time.Millisecond)
	if _, err := v.Verify(t.Context(), tok); err != nil {
		t.Fatalf("provider is back: %v", err)
	}
	p.set(keys, true)
	time.Sleep(30 * time.Millisecond) // older than MaxAge
	if _, err := v.Verify(t.Context(), tok); err != nil {
		t.Fatalf("known key while the provider is down: %v", err)
	}
}

func TestBadConfig(t *testing.T) {
	for _, c := range []jwt.Config{
		{}, {Issuer: "i", Audience: "a"}, {Issuer: "i", JWKSURL: "https://x.example"},
		{Audience: "a", JWKSURL: "https://x.example"}, {Issuer: "i", Audience: "a", JWKSURL: "keys.json"},
	} {
		if _, err := jwt.New(c); err == nil {
			t.Errorf("New(%+v) = nil error", c)
		}
	}
}

func Example() {
	verifier, err := jwt.New(jwt.Config{
		Issuer:   "https://id.example.com/",
		Audience: "orders-api",
		JWKSURL:  "https://id.example.com/.well-known/jwks.json",
	})
	if err != nil {
		panic(err)
	}
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _ := auth.FromContext(r.Context())
		_, _ = fmt.Fprintln(w, "hello", c.Subject)
	})
	h := httpx.Chain(api, httpx.Authenticate(verifier))

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	fmt.Println(w.Code)
	// Output: 401
}
