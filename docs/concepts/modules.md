# Modules and imports

go-corekit is one repository with **several Go modules**. The root module has no third-party
dependencies. Each adapter that needs a library (Kafka client, Mongo driver, Gin…) has its own `go.mod`.

## Why not one module?

We tested both layouts ([ADR 0001](../adr/0001-multi-module-layout.md)). With a single module, a
service that imports only the HTTP helpers would **not** download Kafka code and its binary is the
same size — Go is smart about that. But all of Kafka's and Mongo's dependencies would still join the
service's module graph and act as **minimum versions**. In the test, a service that wanted
`golang.org/x/text v0.20.0` was forced up to `v0.41.0` by an adapter it never used.

With separate modules that does not happen.

## How to import

```go
import (
    "github.com/AndreeJait/go-corekit/pubsub"        // port, from the root module
    "github.com/AndreeJait/go-corekit/pubsub/kafka"  // adapter, its own module
)
```

`go get` each adapter module you use. Each module has its own version, for example `pubsub/kafka/v0.3.1`.
