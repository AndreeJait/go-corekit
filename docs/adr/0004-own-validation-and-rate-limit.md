# 0004 — Own validation and rate limiter

**Status:** Accepted · **Date:** 2026-12-29

## Context

Public APIs need request validation and rate limits. The usual libraries are
go-playground/validator (struct tags) and `golang.org/x/time/rate` (token bucket, one process). The
root module is standard library only ([ADR 0001](0001-multi-module-layout.md)).

## Test

**Validation (H18).** The same request (6 fields, nested items) with our functions and with
go-playground/validator v10.

| Criterion | Own `validate` | go-playground |
|---|---|---|
| Caller code | 14 lines | tags on the struct |
| One-time glue for the same answer | none | 43 lines (JSON names, messages, `errs`) |
| Reports every field, by JSON path | ✅ | ✅ with the glue |
| Same fields found in 4 cases | ✅ | ✅ |
| Extra modules | 0 | 7 |
| Valid request | 1.5 µs, 10 allocs | 4.8 µs, 13 allocs |

**Rate limit (H19).** GCRA in one Lua script; 3 instances, 300 req/s offered, limit 100 req/s, 30 s.

| Criterion | Result |
|---|---|
| Allowed within ±5% | ✅ 3,009 of 3,000 (+0.3%) |
| `RetryAfter` enough and needed | ✅ 20/20 and 20/20 |
| p99 of the Redis call < 1 ms | ❌ 1.45 ms. A bare `PING` took 1.21 ms on the same path, so no Redis call could pass on that machine; the script adds about 0.24 ms |
| Same suite for memory and Redis | ✅ |
| Control: `x/time/rate` in each instance | all 9,000 let through, 3 × the limit |

## Decision

- `validate`: our own functions, in the root module.
- `ratelimit`: a port with GCRA in memory (root) and on Redis (module). The missed latency criterion
  does not change this: every shared limiter needs that round trip.

## Consequences

- With `validate`, rules are code next to the request type, not tags. A service that prefers tags can
  still return `errs.Error` with `Fields` itself.
- A request behind the Redis limiter pays one round trip to Redis. Use `ratelimit/memory` where a limit
  per instance is good enough.
