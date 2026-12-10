# Ports and adapters

A **port** is an interface that describes what your application needs, in its own words:
"publish an event", "get a value from cache". An **adapter** is one implementation of that port
for a real technology: Kafka, Redis, Postgres.

```mermaid
flowchart LR
    core["Your business code"] -- uses --> port(["Port: pubsub.Publisher"])
    kafka["Adapter: pubsub/kafka"] -. implements .-> port
    nats["Adapter: pubsub/nats"] -. implements .-> port
    mem["Adapter: in-memory (tests)"] -. implements .-> port
```

Your business code imports only the port. `main.go` decides which adapter to plug in.
Tests plug in the in-memory adapter, so they need no running Kafka.

## Rules in go-corekit

- Ports live in the **root module** and use only the standard library.
- Every port ships with an **in-memory implementation** for tests.
- Adapters live in **their own module** and depend on the root module, never the other way around.
- Every adapter passes the **same shared test suite** for its port, so all adapters behave the same.
