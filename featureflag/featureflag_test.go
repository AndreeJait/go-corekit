package featureflag_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/AndreeJait/go-corekit/featureflag"
)

func TestEnv(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(old)

	t.Setenv("FEATURE_NEW_CHECKOUT", "true")
	t.Setenv("FEATURE_OFF", "0")
	t.Setenv("FEATURE_BAD", "maybe")
	t.Setenv("FEATURE_EMPTY", "")
	t.Setenv("FEATURE_BANNER_V2", "blue")
	f, ctx := featureflag.FromEnv("FEATURE_"), t.Context()
	for _, c := range []struct {
		name      string
		def, want bool
	}{
		{"new-checkout", false, true}, {"New.Checkout", false, true}, {"off", true, false},
		{"bad", true, true}, {"bad", false, false}, {"empty", true, true}, {"missing", true, true},
	} {
		if got := f.Bool(ctx, c.name, c.def); got != c.want {
			t.Errorf("Bool(%q, %v) = %v", c.name, c.def, got)
		}
	}
	if s := f.String(ctx, "banner-v2", "red"); s != "blue" {
		t.Errorf("String = %q", s)
	}
	if s := f.String(ctx, "empty", "red"); s != "red" {
		t.Errorf("empty String = %q", s)
	}
	if n := strings.Count(logs.String(), "FEATURE_BAD"); n != 1 {
		t.Errorf("bad value logged %d times, want once", n)
	}
}

func TestMap(t *testing.T) {
	m, ctx := featureflag.Map{"a": "true", "b": "x"}, t.Context()
	if !m.Bool(ctx, "a", false) || m.Bool(ctx, "b", false) || !m.Bool(ctx, "c", true) ||
		m.String(ctx, "b", "") != "x" || m.String(ctx, "c", "def") != "def" {
		t.Fatal("wrong values")
	}
}

func Example() {
	_ = os.Setenv("FEATURE_NEW_CHECKOUT", "true")
	var flags featureflag.Flags = featureflag.FromEnv("FEATURE_")
	fmt.Println(flags.Bool(context.Background(), "new-checkout", false))
	fmt.Println(flags.String(context.Background(), "banner", "none"))
	// Output:
	// true
	// none
}
