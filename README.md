# go-corekit

[![ci](https://github.com/AndreeJait/go-corekit/actions/workflows/ci.yml/badge.svg)](https://github.com/AndreeJait/go-corekit/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/AndreeJait/go-corekit.svg)](https://pkg.go.dev/github.com/AndreeJait/go-corekit)
[![Docs](https://img.shields.io/badge/docs-site-blue)](https://andreejait.github.io/go-corekit/)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)

A growing, modular toolkit for building Go applications — clean interfaces with
swappable implementations, plus everyday helpers. Import only what you need.

> **Status: early (v0).** The API can still change between minor versions.
> See [versioning](https://andreejait.github.io/go-corekit/versioning/).

## Idea

- **Ports first.** Each capability (cache, pub/sub, SQL, scheduler, HTTP, RPC…) is an interface in the
  root module.
- **Swappable adapters.** Implementations (Redis, Kafka, Postgres, Gin…) are separate Go modules.
  Swap one for another without touching your business code.
- **Import only what you need.** Adapters are separate modules, so their dependencies never become
  your dependencies unless you import them.
- **Standard library first.** Third-party libraries only where they add real value.

## Install

```sh
go get github.com/AndreeJait/go-corekit
```

The root module (standard library only) gives you:

| Package | For |
|---|---|
| `app` | run HTTP servers, consumers and jobs together; graceful shutdown |
| `config`, `logger`, `errs` | env config, `slog` with context fields, typed errors → status codes |
| `httpx`, `health` | `net/http` server, middleware, JSON helpers; liveness/readiness |
| `debug` | debug server: pprof, runtime stats, build info, live log level |
| `validate`, `page`, `id` | request validation with every wrong field; signed page cursors; ids that sort by time |
| `retry`, `resilience`, `httpclient` | backoff with jitter; circuit breaker and bulkhead; HTTP client |
| `clock`, `featureflag` | time a test can control; feature flags |
| `cache`, `pubsub`, `sqldb`, `scheduler`, `lock`, `idempotency`, `ratelimit`, `auth` | ports + in-memory adapters + shared test suites |

Adapters are separate modules. Install only the ones you use, for example:

```sh
go get github.com/AndreeJait/go-corekit/pubsub/kafka
```

18 adapter modules, all released:

| Area | Modules |
|---|---|
| SQL and documents | `sql/postgres`, `sql/mysql`, `sql/migrate`, `mongo` |
| Redis | `cache/redis`, `idempotency/redis`, `pubsub/redisstream`, `scheduler/redis` |
| Messaging | `pubsub/kafka`, `pubsub/rabbitmq`, `pubsub/nats` |
| Outbox and idempotency | `outbox/postgres`, `outbox/mysql`, `idempotency/postgres` |
| HTTP and RPC | `http/gin`, `http/echo`, `rpc/connect` |
| Observability | `otel` |

Details for each: the [package map](https://andreejait.github.io/go-corekit/packages/).

## Quick start

A small HTTP service with health checks, typed errors, request logs and graceful shutdown, using
only the root module: copy the example from
[Getting started](https://andreejait.github.io/go-corekit/getting-started/#a-first-service), then

```sh
go mod init example.com/first && go get github.com/AndreeJait/go-corekit && go mod tidy
go run .
```

In a second terminal:

```sh
curl localhost:8080/orders/7   # 404 {"error":{"code":"not_found","message":"order 7 not found",...}}
```

`Ctrl+C` stops it gracefully.

## Documentation

- Guides and concepts: https://andreejait.github.io/go-corekit/
- API reference: https://pkg.go.dev/github.com/AndreeJait/go-corekit

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Security issues: see [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE)
