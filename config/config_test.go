package config_test

import (
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/config"
)

type DB struct {
	URL      string `env:"URL" required:"true"`
	MaxConns int32  `env:"MAX_CONNS" default:"10"`
}

type Config struct {
	Name     string        `env:"NAME" default:"svc"`
	Port     int           `env:"PORT" default:"8080"`
	Debug    bool          `env:"DEBUG"`
	Ratio    float64       `env:"RATIO" default:"0.5"`
	Timeout  time.Duration `env:"TIMEOUT" default:"5s"`
	Brokers  []string      `env:"BROKERS" default:"a:9092,b:9092"`
	MaxBytes uint64        `env:"MAX_BYTES" default:"1048576"`
	Level    slog.Level    `env:"LOG_LEVEL" default:"info"`
	Ports    []int         `env:"PORTS"`
	DB       DB            `envPrefix:"DB_"`
	Ignored  string
	private  string //nolint:unused // checks that unexported fields are skipped
}

func from(vars map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := vars[k]; return v, ok }
}

func TestDefaultsAndTypes(t *testing.T) {
	var c Config
	err := config.LoadWith(from(map[string]string{
		"DB_URL": "postgres://x", "DEBUG": "true", "PORT": "9000",
		"BROKERS": "k1:9092, k2:9092", "LOG_LEVEL": "debug", "PORTS": "1,2", "NAME": "",
	}), &c)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{Name: "svc", Port: 9000, Debug: true, Ratio: 0.5, Timeout: 5 * time.Second,
		Brokers: []string{"k1:9092", "k2:9092"}, MaxBytes: 1048576, Level: slog.LevelDebug,
		Ports: []int{1, 2}, DB: DB{URL: "postgres://x", MaxConns: 10}}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("\n got %+v\nwant %+v", c, want)
	}
}

func TestErrorsNameTheVariable(t *testing.T) {
	var c Config
	err := config.LoadWith(from(map[string]string{"PORT": "abc", "LOG_LEVEL": "loud"}), &c)
	if err == nil {
		t.Fatal("want error")
	}
	msg := err.Error()
	for _, want := range []string{"DB_URL: required", `PORT="abc"`, `LOG_LEVEL="loud"`} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not contain %q", msg, want)
		}
	}
}

func TestBadDst(t *testing.T) {
	var c Config
	for _, dst := range []any{c, nil, (*Config)(nil), new(int)} {
		if err := config.LoadWith(from(nil), dst); err == nil {
			t.Errorf("LoadWith(%T) = nil error", dst)
		}
	}
}

func TestUnsupportedType(t *testing.T) {
	var c struct {
		M map[string]string `env:"M"`
	}
	if err := config.LoadWith(from(map[string]string{"M": "x"}), &c); err == nil {
		t.Fatal("want error")
	}
}

func TestLoadUsesEnvironment(t *testing.T) {
	t.Setenv("CK_TEST_PORT", "7000")
	var c struct {
		Port int `env:"CK_TEST_PORT"`
	}
	if err := config.Load(&c); err != nil || c.Port != 7000 {
		t.Fatalf("port=%d err=%v", c.Port, err)
	}
}

func Example() {
	type Postgres struct {
		URL      string `env:"URL" required:"true"`
		MaxConns int32  `env:"MAX_CONNS" default:"10"`
	}
	type Config struct {
		HTTPAddr        string        `env:"HTTP_ADDR" default:":8080"`
		ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" default:"15s"`
		LogLevel        slog.Level    `env:"LOG_LEVEL" default:"info"`
		Postgres        Postgres      `envPrefix:"POSTGRES_"`
	}

	// In a service: config.Load(&cfg) reads os.Getenv.
	env := map[string]string{"POSTGRES_URL": "postgres://localhost/orders", "LOG_LEVEL": "debug"}
	var cfg Config
	err := config.LoadWith(func(k string) (string, bool) { v, ok := env[k]; return v, ok }, &cfg)

	fmt.Println(err)
	fmt.Printf("%+v\n", cfg)
	// Output:
	// <nil>
	// {HTTPAddr::8080 ShutdownTimeout:15s LogLevel:DEBUG Postgres:{URL:postgres://localhost/orders MaxConns:10}}
}
