# go-corekit

A growing, modular toolkit for building Go applications — clean interfaces with swappable
implementations, plus everyday helpers. Import only what you need.

!!! warning "Early stage (v0)"
    The API can change between minor versions until v1.0.0. See [Versioning](versioning.md).

## Principles

1. **Ports first.** Every capability starts as a small interface (a *port*) in the root module.
2. **Swappable adapters.** Each implementation (an *adapter*) is its own Go module. Swapping Kafka for
   NATS means changing one constructor call, not your business code.
3. **Import only what you need.** Adapter dependencies never leak into your `go.mod` unless you
   import that adapter. [Why this matters](concepts/modules.md).
4. **Standard library first.** Third-party libraries only where they add real value.
5. **Tested decisions.** Big choices are tested before they are made. See [Decisions](adr/index.md).

## Where to go next

- [Getting started](getting-started.md)
- [Ports and adapters](concepts/ports-and-adapters.md)
- [Package and module map](packages/index.md)
