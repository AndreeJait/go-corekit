// Package e2e holds integration tests for the otel module: one trace across
// HTTP, Postgres, Kafka and Connect, with real servers (testcontainers).
//
// It is its own module so the otel module's go.mod stays small, and it is
// never released: Go module zips leave out nested modules.
package e2e
