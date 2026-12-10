// Package corekit is the root of go-corekit, a modular toolkit for building Go
// applications.
//
// The root module holds the ports (interfaces) and light helpers that only use
// the standard library. Each implementation that needs a third-party library
// (Postgres, Kafka, Redis, Gin, ...) lives in its own Go module under this
// repository, so you only download and depend on what you import.
//
// Packages in this module:
//
//   - app: run components (HTTP server, consumers, scheduler) with graceful shutdown
//   - config: load environment variables into a struct
//   - logger: log/slog setup with context fields
//   - errs: application errors with a kind, mapped to HTTP status
//   - health: liveness and readiness handlers
//   - httpx: net/http server component, middleware, JSON and error helpers
//   - retry: exponential backoff with jitter
//   - resilience: circuit breaker
//   - cache, pubsub, sqldb, scheduler, idempotency: ports, each with an
//     in-memory implementation and a shared test suite for adapters
//
// See https://andreejait.github.io/go-corekit/ for the full documentation.
package corekit
