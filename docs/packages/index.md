# Package and module map

Status: **Planned** → **Preview** (released, API may change) → **Stable** (from v1).

## Root module — `github.com/AndreeJait/go-corekit`

Standard library only. Released together, from **v0.1.0**.

| Package | What it gives you | Status |
|---|---|---|
| [`app`](app.md) | Run several components (HTTP, gRPC, consumers, cron) with graceful shutdown | Preview |
| [`config`](config.md) | Load environment variables into a struct | Preview |
| [`logger`](logger.md) | `log/slog` setup and context fields | Preview |
| [`errs`](errs.md) | Typed application errors, mapped to HTTP status | Preview |
| [`health`](health.md) | Liveness and readiness checks | Preview |
| [`debug`](debug.md) | Debug server: pprof, runtime stats, build info, live log level | Preview |
| [`httpx`](httpx.md) | HTTP server lifecycle, middleware, JSON and error helpers on `net/http` | Preview |
| [`httpclient`](httpclient.md) | HTTP client with timeouts, safe retries and a circuit breaker per host | Preview |
| [`retry`](retry.md) | Retry with exponential backoff and jitter | Preview |
| [`resilience`](resilience.md) | Circuit breaker, bulkhead | Preview |
| [`validate`](validate.md) | Request validation that reports every wrong field | Preview |
| [`page`](page.md) | Pages with signed cursors | Preview |
| [`ratelimit`](ratelimit.md) | Rate limit port + in-memory limiter | Preview |
| [`auth`](auth.md) | Token verifier port, claims in the context | Preview |
| [`lock`](lock.md) | Distributed lock port + in-memory lock | Preview |
| [`clock`](clock.md) | Real and fake time | Preview |
| [`id`](id.md) | Ids that sort by time (UUIDv7) | Preview |
| [`featureflag`](featureflag.md) | Feature flags port + environment variables | Preview |
| [`cache`](cache.md) | Cache port + in-memory adapter | Preview |
| [`pubsub`](pubsub.md) | Publisher / Subscriber ports, in-memory broker, middleware (retry, dead letter, idempotency) | Preview |
| [`sqldb`](sqldb.md) | Transaction manager port + `database/sql` implementation | Preview |
| [`scheduler`](scheduler.md) | Scheduled jobs port + in-process scheduler | Preview |
| [`idempotency`](idempotency.md) | Run once per key; store port + in-memory store | Preview |
| [`outbox`](outbox.md) | Publish from inside a DB transaction: store port + relay | Preview |

Each port has a shared test suite for adapters: see [Testing adapters](testing-adapters.md).

## Adapter modules

| Module | Implements | Built on | Status |
|---|---|---|---|
| [`sql/postgres`](sql-postgres.md) | `sqldb` | pgx v5 (+ sqlc friendly) | Preview |
| [`sql/mysql`](sql-mysql.md) | `sqldb` | go-sql-driver/mysql (+ sqlc friendly) | Preview |
| [`sql/migrate`](sql-migrate.md) | migrations for Postgres and MySQL | goose v3 | Preview |
| [`mongo`](mongo.md) | `sqldb` (sessions) + typed collections | mongo-go-driver v2 | Preview |
| [`cache/redis`](cache-redis.md) | `cache` | go-redis v9 | Preview |
| [`idempotency/postgres`](idempotency-stores.md#postgres) | `idempotency` | pgx v5 | Preview |
| [`idempotency/redis`](idempotency-stores.md#redis) | `idempotency` | go-redis v9 | Preview |
| [`pubsub/kafka`](pubsub-kafka.md) | `pubsub` | franz-go | Preview |
| [`pubsub/rabbitmq`](pubsub-rabbitmq.md) | `pubsub` | amqp091-go | Preview |
| [`pubsub/nats`](pubsub-nats.md) | `pubsub` | nats.go (JetStream) | Preview |
| [`pubsub/redisstream`](pubsub-redisstream.md) | `pubsub` | go-redis v9 (Streams) | Preview |
| [`outbox/postgres`](outbox-stores.md#postgres) | `outbox` | pgx v5 | Preview |
| [`outbox/mysql`](outbox-stores.md#mysql) | `outbox` | database/sql (MySQL 8) | Preview |
| [`http/gin`](http-gin.md) | `httpx` conventions (middleware, errors) | Gin v1 | Preview |
| [`http/echo`](http-echo.md) | `httpx` conventions (middleware, errors) | Echo v5 | Preview |
| [`rpc/connect`](rpc-connect.md) | gRPC, gRPC-Web and Connect server + client, health, reflection | connect-go | Preview |
| [`scheduler/redis`](scheduler-redis.md) | `scheduler.Locker` (once per tick across instances) | go-redis v9 | Preview |
| [`ratelimit/redis`](ratelimit-redis.md) | `ratelimit` (one limit across instances) | go-redis v9 | Preview |
| [`lock/postgres`](lock-postgres.md) | `lock` (advisory locks, no Redis needed) | pgx v5 | Preview |
| [`auth/jwt`](auth.md) | `auth.Verifier` for JWTs with a JWKS URL | golang-jwt v5 | Preview |
| [`otel`](otel.md) | Traces and metrics setup; HTTP, pubsub and log tracing | OpenTelemetry | Preview |

Names can still change before each package's first release.
