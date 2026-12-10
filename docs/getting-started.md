# Getting started

## Requirements

Go 1.25 or newer. We support the two latest Go releases, the same as the Go team.

## Install the root module

```sh
go get github.com/AndreeJait/go-corekit
```

The root module only uses the standard library. It holds the ports (interfaces) and light helpers.

## Add an adapter

Each adapter is a separate module. Install only the ones you use:

```sh
go get github.com/AndreeJait/go-corekit/pubsub/kafka   # example, see the package map for status
```

## Use it inside a hexagonal service

go-corekit is built to be used with
[go-hex-starter](https://github.com/AndreeJait/go-hex-starter): your core depends on the
ports, and `main.go` picks the adapters.

!!! note
    The first packages are being built now. The [package map](packages/index.md) shows what is
    available and what is planned.
