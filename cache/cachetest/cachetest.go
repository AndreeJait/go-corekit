// Package cachetest is the shared test suite for [cache.Cache] adapters.
// Every adapter runs it, so all adapters behave the same:
//
//	func TestSuite(t *testing.T) {
//		cachetest.Run(t, func(t *testing.T) cache.Cache { return newRedisCache(t) })
//	}
//
// The suite uses random key names, so it can share a server with other tests.
// It waits for TTLs to expire with real time and takes about one second.
package cachetest

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/cache"
)

// TTL is the short expiry used by the suite. Adapters must honour TTLs with
// at least this precision.
const TTL = 300 * time.Millisecond

// Run runs the suite. newCache is called once per sub-test.
func Run(t *testing.T, newCache func(t *testing.T) cache.Cache) {
	tests := []struct {
		name string
		fn   func(t *testing.T, c cache.Cache, key func(string) string)
	}{
		{"MissingKeyIsErrNotFound", missing},
		{"SetThenGet", setGet},
		{"SetOverwrites", overwrite},
		{"EmptyValue", emptyValue},
		{"Delete", deleteKey},
		{"DeleteMissingIsNoError", deleteMissing},
		{"TTLExpires", ttlExpires},
		{"ZeroTTLNeverExpires", zeroTTL},
		{"SetResetsTTL", setResetsTTL},
		{"ValuesAreCopied", copied},
		{"Concurrent", concurrent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			prefix := "cachetest:" + rand.Text() + ":"
			tt.fn(t, newCache(t), func(k string) string { return prefix + k })
		})
	}
}

func get(t *testing.T, c cache.Cache, key string) ([]byte, error) {
	t.Helper()
	v, err := c.Get(t.Context(), key)
	if err != nil && !errors.Is(err, cache.ErrNotFound) {
		t.Fatalf("Get(%q): unexpected error %v", key, err)
	}
	return v, err
}

func set(t *testing.T, c cache.Cache, key, value string, ttl time.Duration) {
	t.Helper()
	if err := c.Set(t.Context(), key, []byte(value), ttl); err != nil {
		t.Fatalf("Set(%q): %v", key, err)
	}
}

func wantValue(t *testing.T, c cache.Cache, key, want string) {
	t.Helper()
	v, err := get(t, c, key)
	if err != nil {
		t.Fatalf("Get(%q): %v, want %q", key, err, want)
	}
	if string(v) != want {
		t.Fatalf("Get(%q) = %q, want %q", key, v, want)
	}
}

func wantMissing(t *testing.T, c cache.Cache, key string) {
	t.Helper()
	if v, err := get(t, c, key); !errors.Is(err, cache.ErrNotFound) {
		t.Fatalf("Get(%q) = %q, %v; want ErrNotFound", key, v, err)
	}
}

func missing(t *testing.T, c cache.Cache, key func(string) string) {
	wantMissing(t, c, key("nope"))
}

func setGet(t *testing.T, c cache.Cache, key func(string) string) {
	set(t, c, key("a"), "1", time.Minute)
	set(t, c, key("b"), "2", time.Minute)
	wantValue(t, c, key("a"), "1")
	wantValue(t, c, key("b"), "2")
}

func overwrite(t *testing.T, c cache.Cache, key func(string) string) {
	set(t, c, key("a"), "old", time.Minute)
	set(t, c, key("a"), "new", time.Minute)
	wantValue(t, c, key("a"), "new")
}

func emptyValue(t *testing.T, c cache.Cache, key func(string) string) {
	set(t, c, key("a"), "", time.Minute)
	v, err := get(t, c, key("a"))
	if err != nil || len(v) != 0 {
		t.Fatalf("Get = %q, %v; want empty value and no error", v, err)
	}
}

func deleteKey(t *testing.T, c cache.Cache, key func(string) string) {
	set(t, c, key("a"), "1", time.Minute)
	set(t, c, key("b"), "2", time.Minute)
	if err := c.Delete(t.Context(), key("a")); err != nil {
		t.Fatal(err)
	}
	wantMissing(t, c, key("a"))
	wantValue(t, c, key("b"), "2")
}

func deleteMissing(t *testing.T, c cache.Cache, key func(string) string) {
	if err := c.Delete(t.Context(), key("nope")); err != nil {
		t.Fatalf("Delete(missing) = %v", err)
	}
}

func ttlExpires(t *testing.T, c cache.Cache, key func(string) string) {
	set(t, c, key("a"), "1", TTL)
	wantValue(t, c, key("a"), "1")
	time.Sleep(TTL + 200*time.Millisecond)
	wantMissing(t, c, key("a"))
}

func zeroTTL(t *testing.T, c cache.Cache, key func(string) string) {
	set(t, c, key("a"), "1", 0)
	time.Sleep(TTL + 200*time.Millisecond)
	wantValue(t, c, key("a"), "1")
	_ = c.Delete(context.WithoutCancel(t.Context()), key("a"))
}

func setResetsTTL(t *testing.T, c cache.Cache, key func(string) string) {
	set(t, c, key("a"), "1", TTL)
	set(t, c, key("a"), "2", time.Minute)
	time.Sleep(TTL + 200*time.Millisecond)
	wantValue(t, c, key("a"), "2")
}

func copied(t *testing.T, c cache.Cache, key func(string) string) {
	v := []byte("abc")
	if err := c.Set(t.Context(), key("a"), v, time.Minute); err != nil {
		t.Fatal(err)
	}
	v[0] = 'X'
	got, _ := get(t, c, key("a"))
	if !bytes.Equal(got, []byte("abc")) {
		t.Fatalf("changing the slice after Set changed the stored value: %q", got)
	}
	got[0] = 'Y'
	wantValue(t, c, key("a"), "abc")
}

func concurrent(t *testing.T, c cache.Cache, key func(string) string) {
	var wg sync.WaitGroup
	errs := make(chan error, 16*50)
	for g := range 16 {
		wg.Go(func() {
			for i := range 50 {
				k := key(fmt.Sprintf("k%d", i%5))
				val := fmt.Sprintf("v%d-%d", g, i)
				if err := c.Set(t.Context(), k, []byte(val), time.Minute); err != nil {
					errs <- err
				}
				if _, err := c.Get(t.Context(), k); err != nil && !errors.Is(err, cache.ErrNotFound) {
					errs <- err
				}
				if i%10 == 0 {
					if err := c.Delete(t.Context(), k); err != nil {
						errs <- err
					}
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}
