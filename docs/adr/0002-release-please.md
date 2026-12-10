# 0002 — Releases with release-please

**Status:** Accepted · **Date:** 2026-12-10

## Context

With [several modules](0001-multi-module-layout.md), hand-made tags are error-prone: Go needs nested
module tags in the form `<folder>/vX.Y.Z`, and a wrong tag is permanent once the Go proxy fetches it.

## Test

A public scratch repo with a root module and a nested `kafkax` module, using the release-please
GitHub Action.

| Check | Result |
|---|---|
| Root tag | `v0.1.0` ✅ |
| Nested tag | `kafkax/v0.1.0`, then `kafkax/v0.1.1` ✅ |
| `fix(kafkax)` bumps only kafkax | root stayed 0.1.0 ✅ |
| One CHANGELOG per module | ✅ |
| `go list -m` through proxy.golang.org | all versions resolve ✅ |

Two problems found and fixed during the test:

1. Without `"initial-version": "0.1.0"`, the first release proposed was **v1.0.0**.
2. The repository setting *Allow GitHub Actions to create and approve pull requests* must be on,
   otherwise the action fails to open the release PR.

## Decision

Use release-please with: `tag-separator: "/"`, `include-v-in-tag: true`,
`bump-minor-pre-major: true`, `initial-version: "0.1.0"`, and for the root package
`include-component-in-tag: false`. Each new adapter module is added as a package in
`release-please-config.json`.
