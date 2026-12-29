// Package featureflag turns parts of a service on and off without a new
// build.
//
//	flags := featureflag.FromEnv("FEATURE_")
//	if flags.Bool(ctx, "new-checkout", false) { ... } // FEATURE_NEW_CHECKOUT=true
//
// [Flags] is the port. [Env] reads environment variables, which is enough
// for flags that change with a deploy; [Map] is for tests. A flag service
// with targeting can be added behind the same port, which is why the calls
// take a context.
package featureflag

import (
	"context"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
)

// Flags reads flags by name. A flag that is not set, or cannot be read, has
// the default the caller passes; reading a flag never fails. It is safe for
// concurrent use.
type Flags interface {
	Bool(ctx context.Context, name string, def bool) bool
	String(ctx context.Context, name string, def string) string
}

var (
	_ Flags = (*Env)(nil)
	_ Flags = Map(nil)
)

// Env reads flags from environment variables. Create it with [FromEnv].
type Env struct {
	prefix string
	lookup func(string) (string, bool)
	warned sync.Map // names with a bad value, logged once
}

// FromEnv returns flags read from environment variables: the prefix, then
// the name in upper case with every other character than a letter or digit
// as "_". With prefix "FEATURE_", the flag "new-checkout" is
// FEATURE_NEW_CHECKOUT.
func FromEnv(prefix string) *Env { return &Env{prefix: prefix, lookup: os.LookupEnv} }

// Bool implements [Flags]. Values are those of strconv.ParseBool (true,
// false, 1, 0, …). Any other value counts as not set and is logged once.
func (e *Env) Bool(ctx context.Context, name string, def bool) bool {
	raw := e.String(ctx, name, "")
	if raw == "" {
		return def
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		if _, seen := e.warned.LoadOrStore(name, true); !seen {
			slog.Default().WarnContext(ctx, "feature flag is not a boolean; using the default",
				"variable", e.variable(name), "value", raw, "default", def)
		}
		return def
	}
	return v
}

// String implements [Flags]. An empty variable counts as not set.
func (e *Env) String(_ context.Context, name, def string) string {
	if v, ok := e.lookup(e.variable(name)); ok && v != "" {
		return v
	}
	return def
}

func (e *Env) variable(name string) string {
	return e.prefix + strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		}
		return '_'
	}, name)
}

// Map is a fixed set of flags, for tests: Map{"new-checkout": "true"}. Do
// not change it while it is in use.
type Map map[string]string

// Bool implements [Flags].
func (m Map) Bool(_ context.Context, name string, def bool) bool {
	if v, err := strconv.ParseBool(m[name]); err == nil {
		return v
	}
	return def
}

// String implements [Flags].
func (m Map) String(_ context.Context, name, def string) string {
	if v, ok := m[name]; ok {
		return v
	}
	return def
}
