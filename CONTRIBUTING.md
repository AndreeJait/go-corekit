# Contributing to go-corekit

Thanks for helping. This guide covers setup, the checks CI runs, and how releases work.

## Setup

You need Go 1.25 or newer. No Go installed? Every command below also works in Docker:

```sh
docker run --rm -v "$PWD":/src -w /src golang:1.26 go test ./...
```

## Checks (same as CI)

```sh
go mod tidy -diff          # go.mod/go.sum are tidy
go vet ./...
go test -race ./...
golangci-lint run          # v2, config in .golangci.yml
govulncheck ./...
```

In this repo every folder with its own `go.mod` is a separate module. Run the checks inside that folder.

## Commit messages and PR titles

We use [Conventional Commits](https://www.conventionalcommits.org/). PRs are squash-merged, so the
**PR title** becomes the commit message and decides the next version:

| Title | Release |
|---|---|
| `fix: ...` | patch (0.1.0 → 0.1.1) |
| `feat: ...` | minor (0.1.0 → 0.2.0) |
| `feat!: ...` or `BREAKING CHANGE:` in body | while < v1: minor; from v1: major |
| `docs:`, `chore:`, `ci:`, `test:`, `refactor:` | no release |

Add a scope for the package or module you change, e.g. `feat(cache): ...`.

Do not add a `Co-Authored-By: Claude` line (or any line that names Claude as author or
co-author) to a commit or a PR. CI fails if a commit has one. Turn on the hook that catches it
before you commit, once per clone:

```sh
git config core.hooksPath .githooks
```

If a commit already has the line, remove it with `git commit --amend` or an interactive rebase
before you push.

## Releases

Releases are automated by [release-please](https://github.com/googleapis/release-please).
After merges to `master` it opens a release PR with the version bump and CHANGELOG.
Merging that PR creates the tag and the GitHub Release. Never create or move tags by hand:
Go module versions are permanent once fetched by the Go proxy.

## Code style

- Simple, readable code over clever code.
- Early return instead of nested conditions.
- Every exported identifier has a doc comment; every public package has an `Example` test.

## Adding a new adapter module

1. Create the folder, e.g. `pubsub/nats/`, and run `go mod init github.com/AndreeJait/go-corekit/pubsub/nats`.
2. Implement the port from the root module and run the port's shared test suite against it.
3. Add the module to `release-please-config.json` (`"pubsub/nats": {"release-type": "go", "component": "pubsub/nats"}`)
   and to `.release-please-manifest.json` (`"pubsub/nats": "0.0.0"`).
4. Add its folder to the root package's `exclude-paths`, so its commits don't bump the root module.
5. Add it to `docs/packages/index.md`.
