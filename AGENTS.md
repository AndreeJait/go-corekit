# AGENTS.md

Instructions for coding agents working in this repository. People can read it too: it is the short
version of `CONTRIBUTING.md` and `docs/concepts`.

go-corekit is a toolkit for Go services: **ports** (interfaces) with in-memory adapters in the root
module, and **adapter modules** (Redis, Kafka, Postgres, Gin…) in their own folders with their own
`go.mod`.

## Skills

| Task | Skill |
|---|---|
| Add an adapter module (a new technology for an existing port) | `.agents/skills/add-adapter-module/SKILL.md` |

## Layout

```text
<pkg>/                 root module (github.com/AndreeJait/go-corekit): standard library only
<pkg>/memory/          in-memory adapter of the port, when the port has one
<pkg>/<pkg>test/       shared test suite every adapter of the port must pass
<pkg>/<tech>/go.mod    adapter module, e.g. cache/redis, pubsub/kafka, sql/postgres
docs/                  site (Zensical, reads mkdocs.yml); docs/packages/<name>.md per package
lab/                   experiments, not part of any module
```

## Rules

1. **The root module imports only the standard library.** Code that needs a third-party library
   goes in an adapter module with its own `go.mod`.
2. **Ports live in the root module.** An adapter implements a port from the root and declares it:
   `var _ cache.Cache = (*Cache)(nil)`.
3. **Every adapter passes the port's shared suite** (`cachetest.Run`, `pubsubtest.Run`, …; see
   `docs/packages/testing-adapters.md`). If the adapter shows a behaviour the suite does not cover,
   add a case to the suite so every adapter is checked.
4. **Integration tests use testcontainers-go** and skip with `-short` (in `TestMain` or the test).
5. **The caller owns clients and connections.** Adapters take a client (`goredis.UniversalClient`,
   `*pgxpool.Pool`) and never close it.
6. **Errors are wrapped with context** (`redis cache: get <key>: %w`). Map "not found" to the
   port's sentinel error only when it really means not found, never on connection errors.
7. **Public API is documented.** Package doc comment with a short usage block, a doc comment on
   every exported identifier, and an `Example` test.
8. **Keep go.mod minimal.** Run `go mod tidy` in the module folder. Do not commit `go.work`; it is
   local only.

## Commands

Every folder with a `go.mod` is a separate module. Run the checks inside that folder:

```sh
go mod tidy -diff
go vet ./...
go test -race ./...          # adapter modules need Docker; -short skips integration tests
golangci-lint run            # v2, config in .golangci.yml at the root
govulncheck ./...
```

Docs: `zensical build --strict` (see `docs/requirements.txt`).

## Commits, PRs and releases

- [Conventional Commits](https://www.conventionalcommits.org/) with the module as scope:
  `feat(cache/redis): ...`. PRs are squash-merged; the PR title decides the release.
- release-please releases each module on its own (`cache/redis/v0.1.0`). Never create or move tags.
- release-please excludes root **folders** from the root module, not root-level **files**. A PR
  that changes `mkdocs.yml`, `release-please-config.json` or `.release-please-manifest.json` must
  be a `chore:` PR on its own, or the root module gets a release it should not have.
- Release PRs also edit the manifest: rebase a `chore:` PR on `master` before merging it.
- Do not add a `Co-Authored-By` line or any other line that names an AI assistant as author or
  co-author. CI (`scripts/no-claude-coauthor.sh`) fails on it.

## Docs

- Concepts: `docs/concepts/ports-and-adapters.md`, `docs/concepts/modules.md`
- Decisions: `docs/adr/`
- Packages: `docs/packages/index.md` and one page per package
