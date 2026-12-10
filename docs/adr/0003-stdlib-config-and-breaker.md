# 0003 — Own config loader and circuit breaker

**Status:** Accepted · **Date:** 2026-12-10

## Context

The root module must stay standard-library only ([ADR 0001](0001-multi-module-layout.md)). Two
helpers that every service needs, loading config from the environment and a circuit breaker, are
usually taken from libraries (`caarlos0/env`, `sony/gobreaker`). Using them would add the root
module's first third-party dependencies.

## Test

**Config (H10).** The same test table ran against our own loader and `caarlos0/env` v11.

| Criterion | Own loader | caarlos0/env |
|---|---|---|
| All types, defaults, nested prefix | ✅ | ✅ |
| Missing required variable: error names it | ✅ `DB_URL: required but not set` | ✅ |
| Bad value: error names variable and value | ✅ `PORT="abc": ...` | ❌ names the Go field `Port` |
| Size | 105 lines | — |

**Breaker (H13).** A 7-case suite (trip at threshold, success resets the count, open rejects without
calling, half-open limits concurrent probes, probes close or reopen, 64×2000 concurrent calls all
accounted) ran 3 times with `-race` against our breaker and `gobreaker` v2. Both passed. Ours is
82 lines.

## Decision

- `config`: our own loader, tags `env`, `default`, `required`, `envPrefix`.
- `resilience`: our own `Breaker`. The H13 suite is its test file.

## Consequences

- The root module keeps zero third-party dependencies.
- Features we left out (secrets from files, `${VAR}` expansion, failure-ratio tripping) can be added
  when a real need appears.
