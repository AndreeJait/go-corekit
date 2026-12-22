---
name: add-adapter-module
description: Adds a new adapter module to go-corekit - a folder with its own go.mod that implements a root-module port with a third-party library, passes the port's shared test suite on testcontainers, and is registered with release-please and the docs. Use it when asked to support a new technology (database, broker, cache, router) for an existing port.
---

# Add an adapter module

Docs: `CONTRIBUTING.md` ("Adding a new adapter module"), `docs/concepts/modules.md`,
`docs/packages/testing-adapters.md`, ADR 0001 (multi-module layout), ADR 0002 (release-please).

Example to copy from: `cache/redis` (small), `pubsub/nats` (pub/sub), `sql/postgres` (SQL).

## Two PRs

release-please cannot keep root-level files out of the root module's release. So:

1. **PR 1, `chore: register <path> module`:** `release-please-config.json`,
   `.release-please-manifest.json`, `mkdocs.yml`, `docs/packages/...`. No module code.
2. **PR 2, `feat(<path>): ...`:** only files inside the module folder.

Rebase PR 1 on `master` before merging if a release PR merged meanwhile.

## Steps

Below, `<path>` is the module folder, e.g. `pubsub/sqs`, and `<port>` the root package, e.g.
`pubsub`.

1. **Folder and module**

   ```sh
   mkdir -p <path> && cd <path>
   go mod init github.com/AndreeJait/go-corekit/<path>
   go get github.com/AndreeJait/go-corekit@latest
   ```

   Use the `go` version the other adapter modules use (see `cache/redis/go.mod`).

2. **Code** in `<path>/<name>.go`:
   - package doc comment with a short usage block (see `cache/redis/redis.go`);
   - `var _ <port>.<Interface> = (*<Type>)(nil)`;
   - a constructor that takes the client and functional options (`WithPrefix`, `WithLogger`);
   - the caller owns the client; do not close it;
   - wrapped errors with the module name and the key or topic;
   - a `Check(client)` for `health` if the technology can be pinged.

3. **Tests** in `<path>/<name>_test.go` (package `<name>_test`):
   - start the server with testcontainers-go once in `TestMain`; exit 0 with a log line when
     `testing.Short()`;
   - run the shared suite: `<port>test.Run(t, func(t *testing.T) <port>.<Interface> { ... })`;
   - tests for behaviour only this adapter has (options, error wrapping, reconnect);
   - an `Example` test;
   - slow containers: raise both the testcontainers start deadline and the wait-strategy timeout.

4. **Module README** `<path>/README.md`, same shape as `cache/redis/README.md`: one line on what it
   is, `go get`, links to the guide and to pkg.go.dev, and that tests need Docker.

5. **Register it** (PR 1):
   - `release-please-config.json`: `"<path>": {"release-type": "go", "component": "<path>"}`, and
     add `"<path>"` to the root package's `exclude-paths`;
   - `.release-please-manifest.json`: `"<path>": "0.0.0"`;
   - `docs/packages/<path-with-dashes>.md` (example, behaviour, options; same shape as
     `docs/packages/cache-redis.md`), a row in `docs/packages/index.md`, and the page in the
     `mkdocs.yml` nav.

   CI finds the module by its `go.mod`; no workflow change is needed.

## Done when

In `<path>`:

```sh
go mod tidy -diff && go vet ./...
go test -race ./...           # with Docker: the shared suite passes
go test -short ./...          # without Docker: skips cleanly
golangci-lint run
govulncheck ./...
```

and at the root `zensical build --strict` passes. The root module's `go.mod` is unchanged.
