package jwt

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"sync"
	"time"
)

// loadError means the keys could not be loaded, so nothing can be said
// about the token.
type loadError struct{ err error }

func (e *loadError) Error() string { return "load keys: " + e.err.Error() }
func (e *loadError) Unwrap() error { return e.err }

var errUnknownKey = errors.New("unknown key id")

// keySet is the provider's public keys by key id.
type keySet struct {
	url        string
	client     *http.Client
	maxAge     time.Duration
	minRefresh time.Duration

	mu     sync.RWMutex
	keys   map[string]key
	loaded time.Time // last successful load

	loading sync.Mutex // held while loading, so there is one load at a time
	tried   time.Time  // last load, successful or not; guarded by loading
	lastErr error      // its error; guarded by loading
}

type key struct {
	public crypto.PublicKey
	alg    string // "" if the provider does not say
}

// get returns the key called kid for a signature made with alg.
func (s *keySet) get(ctx context.Context, kid, alg string) (crypto.PublicKey, error) {
	k, found, fresh := s.lookup(kid)
	if !found || !fresh {
		err := s.refresh(ctx, kid)
		if k, found, _ = s.lookup(kid); !found && err != nil {
			return nil, &loadError{err} // maybe a new key we could not load
		}
	}
	if !found {
		return nil, fmt.Errorf("%w %q", errUnknownKey, kid)
	}
	if k.alg != "" && k.alg != alg {
		return nil, fmt.Errorf("key %q is for %s, not %s", kid, k.alg, alg)
	}
	return k.public, nil // golang-jwt checks that the key type fits alg
}

func (s *keySet) lookup(kid string) (k key, found, fresh bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	k, found = s.keys[kid]
	if !found && kid == "" && len(s.keys) == 1 { // providers with one key may leave the id out
		for _, k = range s.keys {
			found = true
		}
	}
	return k, found, time.Since(s.loaded) < s.maxAge
}

// refresh loads the keys unless that was tried less than minRefresh ago, or
// another call just loaded the key.
func (s *keySet) refresh(ctx context.Context, kid string) error {
	s.loading.Lock()
	defer s.loading.Unlock()
	if _, found, fresh := s.lookup(kid); found && fresh {
		return nil
	}
	if time.Since(s.tried) < s.minRefresh {
		return s.lastErr
	}
	// One caller that gives up must not fail the load for the others; the
	// client's timeout limits it.
	keys, err := s.load(context.WithoutCancel(ctx))
	s.tried, s.lastErr = time.Now(), err
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys, s.loaded = keys, time.Now()
	return nil
}

func (s *keySet) load(ctx context.Context) (map[string]key, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", s.url, resp.Status)
	}
	var doc struct {
		Keys []jwk `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		return nil, fmt.Errorf("GET %s: %w", s.url, err)
	}
	keys := map[string]key{}
	for _, j := range doc.Keys {
		if j.Use != "" && j.Use != "sig" {
			continue // an encryption key
		}
		if pub, err := j.public(); err == nil { // skip key types we do not know
			keys[j.Kid] = key{public: pub, alg: j.Alg}
		}
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("GET %s: no usable keys", s.url)
	}
	return keys, nil
}

// jwk is a public key as JSON (RFC 7517, 7518, 8037).
type jwk struct {
	Kid, Kty, Use, Alg, Crv, N, E, X, Y string
}

func (j jwk) public() (crypto.PublicKey, error) {
	switch j.Kty {
	case "RSA":
		n, err1 := decode(j.N)
		e, err2 := decode(j.E)
		if err := errors.Join(err1, err2); err != nil {
			return nil, err
		}
		exp := new(big.Int).SetBytes(e)
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n)}
		if pub.N.BitLen() < 2048 || !exp.IsInt64() || exp.Int64() < 3 || exp.Int64() > 1<<31-1 {
			return nil, errors.New("weak or bad RSA key")
		}
		pub.E = int(exp.Int64())
		return pub, nil
	case "EC":
		curve, ok := map[string]elliptic.Curve{"P-256": elliptic.P256(), "P-384": elliptic.P384(), "P-521": elliptic.P521()}[j.Crv]
		if !ok {
			return nil, fmt.Errorf("unknown curve %q", j.Crv)
		}
		x, err1 := decode(j.X)
		y, err2 := decode(j.Y)
		if err := errors.Join(err1, err2); err != nil {
			return nil, err
		}
		size := (curve.Params().BitSize + 7) / 8
		if len(x) != size || len(y) != size {
			return nil, errors.New("bad EC key")
		}
		// ParseUncompressedPublicKey checks that the point is on the curve.
		return ecdsa.ParseUncompressedPublicKey(curve, append(append([]byte{4}, x...), y...))
	case "OKP":
		x, err := decode(j.X)
		if err != nil || j.Crv != "Ed25519" || len(x) != ed25519.PublicKeySize {
			return nil, errors.New("bad Ed25519 key")
		}
		return ed25519.PublicKey(x), nil
	}
	return nil, fmt.Errorf("unknown key type %q", j.Kty)
}

func decode(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(s) }
