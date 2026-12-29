# rpc/connect

Serve and call RPC services with [connect-go](https://connectrpc.com/). One handler speaks
**gRPC**, **gRPC-Web** and the **Connect** protocol (plain HTTP/JSON), so grpc-go clients, browsers
and `curl` all work.

```sh
go get github.com/AndreeJait/go-corekit/rpc/connect
```

The package is named `connect` like connect-go, so import it under another name:

```go
import connectkit "github.com/AndreeJait/go-corekit/rpc/connect"
```

## Server

```go
mux := http.NewServeMux()
mux.Handle(ordersv1connect.NewOrderServiceHandler(handler,
    connectkit.ServerOptions(log, 10*time.Second)))
connectkit.MountHealthAndReflection(mux, checks, ordersv1connect.OrderServiceName)

a.Add("rpc", connectkit.NewServer(":8081", mux))
```

`NewServer` is an [httpx](httpx.md) server (an [app](app.md) component with graceful shutdown) that
speaks HTTP/1.1 and cleartext HTTP/2 ("h2c"), which gRPC needs without TLS. Its read and write
timeouts are off so long streams are not cut; limit calls with the `Timeout` interceptor instead.

Handlers return [errs](errs.md) errors like the rest of the service; the interceptors turn them into
RPC codes.

## Interceptors

`ServerOptions(log, timeout)` is the recommended set, outermost first:

| Interceptor | In handlers | In clients |
|---|---|---|
| `RequestID()` | Reads `X-Request-ID` (gRPC metadata `x-request-id`) or makes one, puts it in the context, sends it back. Behind `httpx.RequestID` it uses that id, so the response has one. Errors also get `X-Trace-ID` when the context has a trace id (see [otel](otel.md)) | Sends the context's request id |
| `Log(log)` | One line per call: procedure, protocol, code, duration. Server faults = error, other errors = warn | — |
| `Recover(log)` | Panic → `internal` for the client, error log with the stack | — |
| `Timeout(d)` | Deadline for every call | Deadline for unary calls |
| `Errors()` | `errs` kind → RPC code (below) | RPC code → `errs` kind |

`ClientOptions(timeout)` is `RequestID`, `Timeout` (unary only) and `Errors` for generated clients.

## Errors

| errs kind | RPC code | HTTP (Connect protocol) |
|---|---|---|
| `Invalid` | `invalid_argument` | 400 |
| `NotFound` | `not_found` | 404 |
| `Conflict` | `already_exists` | 409 |
| `Unauthorized` | `unauthenticated` | 401 |
| `Forbidden` | `permission_denied` | 403 |
| `Unavailable` | `unavailable` | 503 |
| `RateLimited` | `resource_exhausted` | 429 |
| `Internal`, plain errors | `internal`, message `internal error` (cause logged, never sent) | 500 |

Context deadline and cancel become `deadline_exceeded` and `canceled`. A `*connect.Error` returned
by a handler is kept as it is.

In clients, `Errors()` maps back: `aborted` and `failed_precondition` also become `Conflict`;
`deadline_exceeded` becomes `Unavailable`; unknown codes are `Internal`. The
`*connect.Error` stays in the chain, so `errors.As` and `connect.CodeOf` still work.
`ToConnectError` and `FromConnectError` do the same by hand.

Wrong input fields ([validate](validate.md)) are sent as a `google.rpc.BadRequest` detail, the standard
one for gRPC, and read back into `errs.Fields` by clients that use `Errors()`.

## Rate limits and tokens

```go
mux.Handle(ordersv1connect.NewOrderServiceHandler(handler,
    connectkit.ServerOptions(log, 10*time.Second),
    connect.WithInterceptors( // after ServerOptions, so refusals are logged and mapped
        connectkit.Authenticate(verifier),
        connectkit.RateLimit(limiter, connectkit.BySubject))))
```

- `Authenticate(v)` checks the bearer token in the `authorization` metadata with an
  [`auth.Verifier`](auth.md): `unauthenticated` without a good one, else the claims are in the context.
- `RateLimit(l, key)` answers `resource_exhausted` over the limit of a [limiter](ratelimit.md), with
  `Retry-After` in the metadata. Count `ByPeer` (address of the connection), `BySubject` (after
  `Authenticate`), or with your own function. A stream counts as one call.

## Health and reflection

`MountHealthAndReflection(mux, checks, services...)` adds:

- the standard gRPC health service, answered from the same [health](health.md) checks as the HTTP
  readiness endpoint. Service `""` (what Kubernetes gRPC probes ask) or a listed service name:
  serving when every check is up. A check name, for example `postgres`: that check alone. Other
  names: `not_found`.
- server reflection v1 and v1alpha, so `grpcurl` and `grpcui` work without `.proto` files.

```sh
grpcurl -plaintext localhost:8081 list
grpcurl -plaintext localhost:8081 grpc.health.v1.Health/Check
curl -X POST -H 'Content-Type: application/json' -d '{"id":"o-1"}' \
  localhost:8081/orders.v1.OrderService/GetOrder
```

## Client

```go
client := ordersv1connect.NewOrderServiceClient(connectkit.NewHTTPClient(), cfg.OrdersURL,
    connect.WithGRPC(), connectkit.ClientOptions(5*time.Second))
```

`NewHTTPClient()` speaks HTTP/2, over TLS for `https://` and cleartext (h2c) for `http://`, so the
gRPC protocol works with servers from `NewServer` or grpc-go. Connecting is limited (dial and TLS
5 s); calls are not, so give them a deadline with the context or `ClientOptions(timeout)`.

## Tracing

Use [otelconnect](https://github.com/connectrpc/otelconnect-go) before `ServerOptions`, with
`WithTrustRemote()` between your own services: see [otel](otel.md#connect).

## Tested

The module's tests re-run the H4 compatibility checks: a grpc-go client calls unary, server stream
and bidi stream methods; plain HTTP/JSON reaches the same handler; a connect client calls a grpc-go
server; interceptors run for grpc-go clients; errs kinds arrive as gRPC codes; reflection and health
answer grpc-go clients. They also cover gRPC-Web, panics, timeouts and the request id round trip.
