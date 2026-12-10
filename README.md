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
| `retry`, `resilience`, `httpclient` | backoff with jitter; circuit breaker; HTTP client with both |
| `cache`, `pubsub`, `sqldb`, `scheduler`, `idempotency` | ports + in-memory adapters + shared test suites |

Adapters are installed one by one, for example (planned):

```sh
go get github.com/AndreeJait/go-corekit/pubsub/kafka
```

## Documentation

- Guides and concepts: https://andreejait.github.io/go-corekit/
- API reference: https://pkg.go.dev/github.com/AndreeJait/go-corekit

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Security issues: see [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE)
