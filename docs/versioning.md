# Versioning and releases

## Semantic versioning

Every module follows [SemVer](https://semver.org/):

- **v0.x.y** — early. A minor bump (v0.3 → v0.4) can include breaking changes; the CHANGELOG says how
  to upgrade.
- **v1.0.0 and later** — breaking changes only in a new major version, with a new import path
  (`/v2`), as Go requires.

## One version per module

Each module is released on its own. Tags carry the module folder:

| Module | Tag example |
|---|---|
| root | `v0.4.0` |
| `pubsub/kafka` | `pubsub/kafka/v0.2.1` |

## How releases happen

Releases are automated with release-please ([ADR 0002](adr/0002-release-please.md)):

1. PRs are merged with [Conventional Commit](https://www.conventionalcommits.org/) titles.
2. release-please opens a release PR per change set, with version bumps and CHANGELOG entries.
3. Merging it creates the tags and GitHub Releases.

## A bad release

Go module versions are permanent: once the Go proxy has a version, it can't be deleted or changed.
If a release is broken we add a `retract` line to that module's `go.mod` and publish a fixed version.
Tags are never moved or deleted.

## Supported Go versions

The two latest Go releases, the same as the Go team's own support policy.
