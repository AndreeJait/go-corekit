# config

Load environment variables into a struct. Standard library only ([why](../adr/0003-stdlib-config-and-breaker.md)).

```go
import "github.com/AndreeJait/go-corekit/config"
```

## Example

```go
type Postgres struct {
    URL      string `env:"URL" required:"true"`
    MaxConns int32  `env:"MAX_CONNS" default:"10"`
}

type Config struct {
    HTTPAddr        string        `env:"HTTP_ADDR" default:":8080"`
    ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" default:"15s"`
    LogLevel        slog.Level    `env:"LOG_LEVEL" default:"info"`
    Brokers         []string      `env:"KAFKA_BROKERS" default:"localhost:9092"`
    Postgres        Postgres      `envPrefix:"POSTGRES_"`
}

var cfg Config
if err := config.Load(&cfg); err != nil {
    log.Fatal(err) // lists every problem at once
}
```

## Tags

| Tag | Meaning |
|---|---|
| `env:"NAME"` | Variable to read |
| `default:"v"` | Used when the variable is missing **or empty** |
| `required:"true"` | Error if missing and no default |
| `envPrefix:"P_"` | On a struct field: load its fields with names prefixed by `P_` |

Supported types: `string`, `bool`, all `int`/`uint`/`float` types, `time.Duration`, any type with
`UnmarshalText` (for example `slog.Level`), and slices of these (comma separated, spaces trimmed).

## Errors

All problems come back together, and each names the **variable**, not the Go field:

```text
config: POSTGRES_URL: required but not set
config: HTTP_PORT="abc": strconv.ParseInt: parsing "abc": invalid syntax
```

`config.LoadWith(lookup, &cfg)` takes any `func(string) (string, bool)`, useful in tests.
