# otel

Set up [OpenTelemetry](https://opentelemetry.io/) traces and metrics for a service, and trace the
go-corekit building blocks: HTTP servers and clients, pubsub publishers and consumers, Connect, pgx,
and the trace id in every log line.

```sh
go get github.com/AndreeJait/go-corekit/otel
```

The package is named `otel` like OpenTelemetry's, so import it under another name:

```go
import otelkit "github.com/AndreeJait/go-corekit/otel"
```

## Setup

```go
type Config struct {
    Otel otelkit.Config `envPrefix:"OTEL_"`
}

tel, err := otelkit.Setup(ctx, cfg.Otel)
if err != nil {
    return err
}
a.OnStop("otel", tel.Shutdown) // register first: stop hooks run in reverse, so it flushes last

log = slog.New(otelkit.LogHandler(log.Handler())) // trace_id and span_id in every record
```

`Setup` sets the global tracer provider, meter provider and propagator (W3C trace context + baggage),
so otelhttp, otelconnect and otelpgx report through it. Call it first in `main`.

| Field | Env (with `envPrefix:"OTEL_"`) | Default |
|---|---|---|
| `ServiceName` | `OTEL_SERVICE_NAME` | required |
| `ServiceVersion` | `OTEL_SERVICE_VERSION` | — |
| `Environment` | `OTEL_ENVIRONMENT` (`deployment.environment.name`) | — |
| `TracesExporter` | `OTEL_TRACES_EXPORTER`: `otlp`, `console`, `none` | `otlp` |
| `MetricsExporter` | `OTEL_METRICS_EXPORTER`: `otlp`, `console`, `none` | `otlp` |
| `Endpoint` | `OTEL_EXPORTER_OTLP_ENDPOINT`, OTLP over HTTP, e.g. `http://otel-collector:4318` | exporter default (`localhost:4318`) |
| `SampleRatio` | `OTEL_TRACES_SAMPLER_ARG`: share of new traces kept; calls that carry a trace follow the caller | `1` |

`OTEL_RESOURCE_ATTRIBUTES` and the other standard `OTEL_EXPORTER_OTLP_*` variables also work. Use
`console` locally to see spans on stdout, `none` to turn an export off.

Each process gets its own `service.instance.id` (a random UUID), so replicas of one service report
separate metric series instead of overwriting each other. To use a stable name, such as the pod name,
set it in `OTEL_RESOURCE_ATTRIBUTES=service.instance.id=...`.

!!! warning "Jaeger takes traces only"
    Jaeger accepts OTLP traces but answers `404` to `/v1/metrics`. If `Endpoint` points straight at
    Jaeger, set `OTEL_METRICS_EXPORTER=none`; otherwise every metrics export fails and `Shutdown`
    returns the error. To keep metrics, send both signals to an OpenTelemetry Collector, which passes
    traces to Jaeger and metrics to Prometheus.

## HTTP

```go
h := httpx.Chain(mux, otelkit.HTTPMiddleware(), httpx.RequestID(), httpx.AccessLog(log), httpx.Recover(log))

client := httpclient.New(httpclient.Options{})
client.Transport = otelkit.HTTPTransport(client.Transport) // one span per call, retries included
```

`HTTPMiddleware` is an `httpx.Middleware`, so it wraps [Gin](http-gin.md) and [Echo](http-echo.md)
engines the same way. Put it first so its span covers the other middleware. It continues a trace sent
by the caller (`traceparent` header) and records the standard HTTP server metrics
(`http.server.request.duration`, …).

Behind an `http.ServeMux`, spans are named after the method and the matched route
(`GET /orders/{id}`), and metrics carry `http.route`, never the raw path. Gin and Echo don't set
`r.Pattern`, so their spans are named after the method only (`GET`); requests that match no route
too.

It also stores the trace id with `logger.WithTraceID`, so errors carry it:
`httpx.WriteError` adds `trace_id` to the body and an `X-Trace-ID` header, and the
[rpc/connect](rpc-connect.md) `RequestID` interceptor adds `X-Trace-ID` to Connect and gRPC error
metadata. Connect handlers mounted behind this middleware get it too. A log line written through
`LogHandler` and a `logger.New` handler carries `trace_id` once.

## Pubsub

```go
pub := otelkit.Publisher(kafkaPublisher)        // or the outbox publisher
h := pubsub.Chain(handle, otelkit.Consume(), middleware.Recover(), middleware.Log(log))
```

`Publisher` gives each message a producer span and puts the trace context in its `Headers`
(`traceparent`); the caller's map is not changed. `Consume` continues that trace with a consumer span
around the handler, and marks it failed when the handler returns an error. Every adapter carries
`Headers`, and the [outbox](outbox.md) stores them, so a trace survives the outbox relay too.

## Connect

Use [otelconnect](https://github.com/connectrpc/otelconnect-go) first, before the
[rpc/connect](rpc-connect.md) interceptors:

```go
otelInt, err := otelconnect.NewInterceptor(otelconnect.WithTrustRemote())
mux.Handle(ordersv1connect.NewOrderServiceHandler(h,
    connect.WithInterceptors(otelInt),            // first: its span covers the rest
    connectkit.ServerOptions(log, 10*time.Second)))
```

By default otelconnect does not trust a caller's trace: the server span starts a new trace and only
links the caller's. Between your own services pass `WithTrustRemote()` to get one trace; at a public
edge leave it out. Clients use `otelconnect.NewInterceptor()` the same way.

## Postgres

```go
pool, err := postgres.Open(ctx, cfg.Postgres, postgres.WithTracer(otelpgx.NewTracer()))
```

[otelpgx](https://github.com/exaring/otelpgx) gives a span per query, a child of the request's span.

## When the collector is down

- `Setup` does not connect to the collector, so the service starts even if it is unreachable.
  It fails only on bad config: no `ServiceName`, or an unknown exporter name.
- Spans are batched and metrics read on a timer, then sent in the background. Requests never wait
  for the collector. If an export fails, the OpenTelemetry SDK retries it, then drops that batch
  and reports the error through the global OpenTelemetry error handler (stderr by default).
- `Shutdown` flushes what is buffered, within the deadline of its context.

## Tested

Unit tests check setup, resource attributes, sampling, HTTP client → server, logs, and HTTP → publish
→ consume as one trace in memory. The `otel/e2e` module checks the same with real servers: HTTP →
service → Postgres, HTTP → Kafka → consumer (and the consumer's log line has the trace id), and a
Connect client → server with `connectkit.ServerOptions` (handler and access log lines have the trace
id).
