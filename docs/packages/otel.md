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

The mux sets the route on the request it receives. Middleware that copies the request
(`httpx.RequestID`, `httpx.Timeout`, anything calling `r.WithContext`) hides it from
`HTTPMiddleware`, and then no request gets `http.route`. Wrap each mux in `otelkit.Route`, as the
innermost handler:

```go
rest := http.NewServeMux() // "GET /v1/orders/{id}", ...
mux := http.NewServeMux()
mux.Handle("/v1/", httpx.Chain(otelkit.Route(rest), httpx.Timeout(5*time.Second)))
h := httpx.Chain(otelkit.Route(mux), otelkit.HTTPMiddleware(), httpx.RequestID(), httpx.AccessLog(log))
```

With nested muxes the innermost matched route wins (`/v1/orders/{id}`, not `/v1/`).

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

## Databases and Redis

Database and Redis calls get spans from the usual OpenTelemetry instrumentation, given to the
go-corekit adapters as options or hooks. They start a span only inside a request, message or job span:
background polls (the outbox relay, an idle stream subscriber, scheduler locks) leave no trace.

| Adapter | How | Library |
|---|---|---|
| [Postgres](sql-postgres.md) | `postgres.Open(ctx, cfg, postgres.WithTracer(otelpgx.NewTracer()))` | [otelpgx](https://github.com/exaring/otelpgx) (child spans only by itself) |
| [MySQL](sql-mysql.md) | `mysql.Open(ctx, cfg, mysql.WithOpenDB(...otelsql.OpenDB...))`, see below | [otelsql](https://github.com/XSAM/otelsql) |
| [MongoDB](mongo.md) | `mongo.Open(ctx, cfg, mongo.WithTracing())` | built in: contrib's otelmongo only supports driver v1 |
| Redis: [cache](cache-redis.md), [idempotency](idempotency-stores.md), [streams](pubsub-redisstream.md), [scheduler lock](scheduler-redis.md) | one hook on the shared client, see below | [redisotel](https://github.com/redis/go-redis/tree/master/extra/redisotel) |

```go
// Redis: the four adapters take your client, so one hook traces them all.
tp := otelkit.ChildSpansOnly(otel.GetTracerProvider())
if err := redisotel.InstrumentTracing(rdb, redisotel.WithTracerProvider(tp)); err != nil {
    return err
}

// MySQL
db, err := mysql.Open(ctx, cfg.MySQL, mysql.WithOpenDB(func(c driver.Connector) *sql.DB {
    return otelsql.OpenDB(c, otelsql.WithTracerProvider(tp),
        otelsql.WithSpanOptions(otelsql.SpanOptions{OmitConnResetSession: true}))
}))
```

`ChildSpansOnly(tp)` wraps a tracer provider so a span starts only under a recording one. redisotel and
otelsql otherwise start a new trace for every call. In the e2e test, one idle Redis stream subscriber
recorded 11 spans in 3.5 s with plain redisotel (group setup, reclaim checks, a blocking read every
second, dials), and none with `ChildSpansOnly`.

## Scheduler jobs

```go
sched := memory.NewScheduler(memory.WithLocker(otelkit.Locker(schedredis.New(rdb))))
sched.Add(otelkit.Job(scheduler.Job{Name: "expire-orders", Schedule: scheduler.Every(time.Minute), Run: expire}))
```

`Job` gives each run a span named `job <name>`. The job's Redis, SQL and HTTP calls are its children,
and an error or panic marks it failed. The panic still reaches the scheduler, which logs it. `Locker`
counts ticks skipped because another instance held the lock.

## Outbox relay

```go
store := outboxpg.New(txm)
pub := otelkit.Publisher(outbox.NewPublisher(store))            // business code: trace context saved with each message
relay := outbox.NewRelay(otelkit.OutboxStore(store), kafkaPub)  // relay: traced and measured
```

Each relayed batch gets an `outbox relay` span. It starts a new trace linked to the trace of every
message in the batch, since one batch carries messages from many requests. The consumer still
continues the request's trace, because the saved headers are sent unchanged. Empty polls record
nothing. The [outbox stores](outbox-stores.md) implement `Pending`, which feeds the
`corekit.outbox.pending` gauge.

## Metrics

Every entry point records one histogram (seconds), which gives rate, errors and duration (RED):

| Metric | Recorded by | Labels |
|---|---|---|
| `http.server.request.duration` | `HTTPMiddleware` | `http.route`, `http.request.method`, `http.response.status_code` |
| `http.client.request.duration` | `HTTPTransport` | `server.address`, `http.request.method`, `http.response.status_code` |
| `rpc.server.call.duration` | otelconnect | `rpc.system.name`, `rpc.method` (`orders.v1.OrderService/GetOrder`), `rpc.response.status_code` |
| `messaging.client.operation.duration` | `Publisher` | `messaging.destination.name`, `messaging.operation.name=send`, `error.type` |
| `messaging.process.duration` | `Consume` | `messaging.destination.name`, `messaging.operation.name=process`, `error.type` |
| `corekit.job.duration` | `Job`, `Locker` | `job.name`, `outcome` = `ok`, `error` or `skipped` |
| `corekit.outbox.relay.duration` | `OutboxStore` | `error.type` (rounds that moved messages or failed) |
| `corekit.outbox.relayed` (counter) | `OutboxStore` | `messaging.destination.name` |
| `corekit.outbox.pending` (gauge) | `OutboxStore` + `Pending` | — |

`error.type` is the [errs](errs.md) kind of the error (`internal`, `invalid`, `unavailable`, …), never
its message. Labels never hold IDs or raw paths, so a service stays well under 1,000 series.

## When the collector is down

- `Setup` does not connect to the collector, so the service starts even if it is unreachable.
  It fails only on bad config: no `ServiceName`, or an unknown exporter name.
- Spans are batched and metrics read on a timer, then sent in the background. Requests never wait
  for the collector. If an export fails, the OpenTelemetry SDK retries it, then drops that batch
  and reports the error through the global OpenTelemetry error handler (stderr by default).
- `Shutdown` flushes what is buffered, within the deadline of its context.

## Tested

Unit tests check setup, resource attributes, sampling, HTTP client → server, route names, logs,
HTTP → publish → consume as one trace in memory, job outcomes (two schedulers sharing a locker), the
outbox relay's links and metrics, and the messaging metrics. The `otel/e2e` module checks the same with real servers: HTTP →
service → Postgres, HTTP → Kafka → consumer (and the consumer's log line has the trace id), and a
Connect client → server with `connectkit.ServerOptions` (handler and access log lines have the trace
id), the four Redis adapters on one traced client (an idle subscriber records nothing), and MySQL
through otelsql.
