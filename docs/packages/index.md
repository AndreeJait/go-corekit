# Package and module map

Status: **Planned** → **Preview** (released, API may change) → **Stable** (from v1).

## Root module — `github.com/AndreeJait/go-corekit`

Standard library only.

| Package | What it gives you | Status |
|---|---|---|
| `app` | Run several components (HTTP, gRPC, consumers, cron) with graceful shutdown | Planned |
| `logger` | `log/slog` setup and context fields | Planned |
| `errs` | Typed application errors, mapped to HTTP and gRPC status | Planned |
| `health` | Liveness and readiness checks | Planned |
| `retry` | Retry with exponential backoff and jitter | Planned |
| `cache` | Cache port + in-memory adapter | Planned |
| `pubsub` | Publisher / Subscriber ports + in-memory adapter | Planned |
| `sqldb` | Transaction manager port | Planned |
| `scheduler` | Scheduled jobs port + distributed lock port | Planned |
| `httpx` | HTTP server lifecycle and middleware on `net/http` | Planned |

## Adapter modules

| Module | Implements | Built on | Status |
|---|---|---|---|
| `sql/postgres` | `sqldb` | pgx v5 (+ sqlc friendly) | Planned |
| `sql/mysql` | `sqldb` | go-sql-driver/mysql (+ sqlc friendly) | Planned |
| `mongo` | document store helpers | mongo-go-driver v2 | Planned |
| `cache/redis` | `cache` | go-redis v9 | Planned |
| `pubsub/kafka` | `pubsub` | franz-go | Planned |
| `pubsub/rabbitmq` | `pubsub` | amqp091-go | Planned |
| `pubsub/nats` | `pubsub` | nats.go | Planned |
| `pubsub/redisstream` | `pubsub` | go-redis v9 (Streams) | Planned |
| `http/gin` | `httpx` server | Gin | Planned |
| `http/echo` | `httpx` server | Echo | Planned |
| `rpc/connect` | gRPC / Connect server and client | connect-go | Planned |
| `scheduler/gocron` | `scheduler` | gocron v2 | Planned |
| `otel` | Traces and metrics setup | OpenTelemetry | Planned |

Names can still change before each package's first release.
