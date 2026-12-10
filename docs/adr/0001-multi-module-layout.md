# 0001 — Multi-module layout

**Status:** Accepted · **Date:** 2026-12-10

## Context

go-corekit will have adapters for many technologies (Postgres, MySQL, Mongo, Redis, Kafka, RabbitMQ,
NATS, Gin, Echo…). We had to choose between one Go module for everything, or a light root module
plus one module per adapter. Several modules cost more release work: one tag series per module.

## Test

Same toolkit in both layouts. A consumer app imports only the HTTP helper, with a fresh module cache.

| Measure | One module | Several modules |
|---|---|---|
| Modules in the consumer's graph | 13 | 2 |
| Kafka/Mongo source downloaded | none | none |
| Binary size | 8,463,419 B | 8,463,419 B |
| Consumer asks for `x/text v0.20.0` | forced to **v0.41.0** | stays v0.20.0 |

## Decision

Light root module (ports + standard-library helpers) and **one module per adapter** that needs a
third-party library.

The reason is **version coupling**, not download size: with one module, every adapter's dependencies
become minimum versions for every user.

## Consequences

- Users `go get` each adapter they use.
- Each module has its own tag series (`pubsub/kafka/v0.1.0`), automated by
  [release-please](0002-release-please.md).
- CI runs tests, lint and `govulncheck` per module.
