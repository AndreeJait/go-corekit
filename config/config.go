// Package config loads environment variables into a struct, using struct tags:
//
//	type Config struct {
//		Port    int           `env:"PORT" default:"8080"`
//		DSN     string        `env:"DATABASE_URL" required:"true"`
//		Timeout time.Duration `env:"TIMEOUT" default:"5s"`
//		Brokers []string      `env:"BROKERS" default:"localhost:9092"`
//		Redis   Redis         `envPrefix:"REDIS_"`
//	}
//
// Supported field types: string, bool, all int, uint and float types,
// time.Duration, any type that implements encoding.TextUnmarshaler (for
// example slog.Level), and slices of these (comma separated). Fields of
// struct type with an envPrefix tag are loaded recursively.
//
// An empty variable counts as not set, so its default is used.
// All errors are returned together and name the variable, not the Go field.
package config

import (
	"encoding"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"
)

var (
	durationType      = reflect.TypeFor[time.Duration]()
	textUnmarshalType = reflect.TypeFor[encoding.TextUnmarshaler]()
)

// Load fills the struct pointed to by dst from environment variables.
func Load(dst any) error {
	return LoadWith(os.LookupEnv, dst)
}

// LoadWith is [Load] with a custom lookup function, for tests or other sources.
func LoadWith(lookup func(name string) (string, bool), dst any) error {
	v := reflect.ValueOf(dst)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return errors.New("config: dst must be a non-nil pointer to a struct")
	}
	var errs []error
	load(lookup, v.Elem(), "", &errs)
	return errors.Join(errs...)
}

func load(lookup func(string) (string, bool), v reflect.Value, prefix string, errs *[]error) {
	t := v.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		fv := v.Field(i)
		if p, ok := f.Tag.Lookup("envPrefix"); ok && f.Type.Kind() == reflect.Struct {
			load(lookup, fv, prefix+p, errs)
			continue
		}
		name, ok := f.Tag.Lookup("env")
		if !ok {
			continue
		}
		name = prefix + name
		raw, found := lookup(name)
		if !found || raw == "" {
			raw, found = f.Tag.Lookup("default")
		}
		if !found {
			if f.Tag.Get("required") == "true" {
				*errs = append(*errs, fmt.Errorf("config: %s: required but not set", name))
			}
			continue
		}
		if err := set(fv, raw); err != nil {
			*errs = append(*errs, fmt.Errorf("config: %s=%q: %w", name, raw, err))
		}
	}
}

func set(v reflect.Value, raw string) error {
	if v.Type() == durationType {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return err
		}
		v.SetInt(int64(d))
		return nil
	}
	if reflect.PointerTo(v.Type()).Implements(textUnmarshalType) {
		return v.Addr().Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(raw))
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString(raw)
	case reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return err
		}
		v.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(raw, 10, v.Type().Bits())
		if err != nil {
			return err
		}
		v.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(raw, 10, v.Type().Bits())
		if err != nil {
			return err
		}
		v.SetUint(n)
	case reflect.Float32, reflect.Float64:
		n, err := strconv.ParseFloat(raw, v.Type().Bits())
		if err != nil {
			return err
		}
		v.SetFloat(n)
	case reflect.Slice:
		parts := strings.Split(raw, ",")
		s := reflect.MakeSlice(v.Type(), len(parts), len(parts))
		for i, p := range parts {
			if err := set(s.Index(i), strings.TrimSpace(p)); err != nil {
				return err
			}
		}
		v.Set(s)
	default:
		return fmt.Errorf("unsupported type %s", v.Type())
	}
	return nil
}
