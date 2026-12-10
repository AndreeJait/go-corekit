// Package corekit is the root of go-corekit, a modular toolkit for building Go
// applications.
//
// The root module holds the ports (interfaces) and light helpers that only use
// the standard library. Each implementation that needs a third-party library
// (Postgres, Kafka, Redis, Gin, ...) lives in its own Go module under this
// repository, so you only download and depend on what you import.
//
// See https://andreejait.github.io/go-corekit/ for the full documentation.
package corekit
