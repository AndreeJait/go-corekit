// Package otel sets up OpenTelemetry traces and metrics for a service and
// connects them to the go-corekit building blocks: HTTP servers and clients,
// pubsub publishers and consumers, and slog logs.
//
// The package has the same name as OpenTelemetry's; import it under another
// name:
//
//	import otelkit "github.com/AndreeJait/go-corekit/otel"
//
//	tel, err := otelkit.Setup(ctx, cfg.Otel) // OTEL_SERVICE_NAME, OTEL_EXPORTER_OTLP_ENDPOINT, ...
//	if err != nil {
//		return err
//	}
//	a.OnStop("otel", tel.Shutdown) // first hook: runs last, after all components stopped
//	log = slog.New(otelkit.LogHandler(log.Handler()))
//	h := httpx.Chain(mux, otelkit.HTTPMiddleware(), httpx.RequestID(), ...)
//
// Setup sets the global tracer provider, meter provider and propagator
// (W3C trace context and baggage), so libraries that use the globals
// (otelhttp, otelconnect, otelpgx) report through it.
package otel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	otelapi "go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/exporters/stdout/stdoutmetric"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
	"go.opentelemetry.io/otel/trace"
)

// Exporter values for Config.TracesExporter and Config.MetricsExporter, as
// in the OTEL_TRACES_EXPORTER and OTEL_METRICS_EXPORTER variables.
const (
	ExporterOTLP    = "otlp"    // OTLP over HTTP to Config.Endpoint (or the OTEL_EXPORTER_OTLP_* variables)
	ExporterConsole = "console" // pretty JSON to stdout, for local runs
	ExporterNone    = "none"    // nothing is exported
)

// Config configures [Setup]. The env tags use the standard OpenTelemetry
// variable names when loaded with envPrefix "OTEL_":
//
//	type Config struct {
//		Otel otelkit.Config `envPrefix:"OTEL_"`
//	}
type Config struct {
	// ServiceName is the service.name resource attribute.
	ServiceName string `env:"SERVICE_NAME" required:"true"`
	// ServiceVersion is the service.version resource attribute. Optional.
	ServiceVersion string `env:"SERVICE_VERSION"`
	// Environment is the deployment.environment.name resource attribute,
	// for example "production". Optional.
	Environment string `env:"ENVIRONMENT"`
	// TracesExporter is otlp, console or none.
	TracesExporter string `env:"TRACES_EXPORTER" default:"otlp"`
	// MetricsExporter is otlp, console or none.
	MetricsExporter string `env:"METRICS_EXPORTER" default:"otlp"`
	// Endpoint is the OTLP/HTTP base URL, for example
	// http://otel-collector:4318. Empty means the exporter's own default and
	// OTEL_EXPORTER_OTLP_* variables (http://localhost:4318).
	Endpoint string `env:"EXPORTER_OTLP_ENDPOINT"`
	// SampleRatio is the share of new traces that are recorded, from 0 to 1.
	// Traces started by a caller follow the caller's decision.
	SampleRatio float64 `env:"TRACES_SAMPLER_ARG" default:"1"`
}

// Option configures [Setup], mainly for tests.
type Option func(*options)

type options struct {
	spanExporter sdktrace.SpanExporter
	metricReader sdkmetric.Reader
}

// WithSpanExporter sends spans to e instead of the configured exporter,
// synchronously, for example a tracetest.InMemoryExporter in tests.
func WithSpanExporter(e sdktrace.SpanExporter) Option {
	return func(o *options) { o.spanExporter = e }
}

// WithMetricReader reads metrics with r instead of the configured exporter,
// for example a sdkmetric.ManualReader in tests.
func WithMetricReader(r sdkmetric.Reader) Option {
	return func(o *options) { o.metricReader = r }
}

// Telemetry holds the tracer and meter providers created by [Setup].
type Telemetry struct {
	TracerProvider *sdktrace.TracerProvider
	MeterProvider  *sdkmetric.MeterProvider
}

// Setup creates the tracer and meter providers from cfg, sets them and the
// W3C propagator as the globals, and returns them. Call it first in main,
// before creating clients and servers, and register [Telemetry.Shutdown]
// as a stop hook so buffered data is flushed.
func Setup(ctx context.Context, cfg Config, opts ...Option) (*Telemetry, error) {
	if cfg.ServiceName == "" {
		return nil, errors.New("otel: ServiceName is required")
	}
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	res, err := newResource(cfg)
	if err != nil {
		return nil, err
	}

	tpOpts := []sdktrace.TracerProviderOption{
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(min(max(cfg.SampleRatio, 0), 1)))),
	}
	if o.spanExporter != nil {
		tpOpts = append(tpOpts, sdktrace.WithSyncer(o.spanExporter))
	} else {
		exp, err := spanExporter(ctx, cfg)
		if err != nil {
			return nil, err
		}
		if exp != nil {
			tpOpts = append(tpOpts, sdktrace.WithBatcher(exp))
		}
	}
	tp := sdktrace.NewTracerProvider(tpOpts...)

	mpOpts := []sdkmetric.Option{sdkmetric.WithResource(res)}
	reader := o.metricReader
	if reader == nil {
		if reader, err = metricReader(ctx, cfg); err != nil {
			_ = tp.Shutdown(ctx)
			return nil, err
		}
	}
	if reader != nil {
		mpOpts = append(mpOpts, sdkmetric.WithReader(reader))
	}
	mp := sdkmetric.NewMeterProvider(mpOpts...)

	otelapi.SetTracerProvider(tp)
	otelapi.SetMeterProvider(mp)
	otelapi.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	return &Telemetry{TracerProvider: tp, MeterProvider: mp}, nil
}

func newResource(cfg Config) (*resource.Resource, error) {
	attrs := []resource.Option{
		// One id per process, so replicas of a service report separate
		// series. Later options win: OTEL_RESOURCE_ATTRIBUTES can set it
		// (for example to the pod name).
		resource.WithAttributes(semconv.ServiceInstanceID(uuid.NewString())),
		resource.WithFromEnv(), // OTEL_RESOURCE_ATTRIBUTES
		resource.WithTelemetrySDK(),
		resource.WithHost(),
		resource.WithAttributes(semconv.ServiceName(cfg.ServiceName)),
	}
	if cfg.ServiceVersion != "" {
		attrs = append(attrs, resource.WithAttributes(semconv.ServiceVersion(cfg.ServiceVersion)))
	}
	if cfg.Environment != "" {
		attrs = append(attrs, resource.WithAttributes(semconv.DeploymentEnvironmentName(cfg.Environment)))
	}
	res, err := resource.New(context.Background(), attrs...)
	if err != nil && !errors.Is(err, resource.ErrPartialResource) {
		return nil, fmt.Errorf("otel: resource: %w", err)
	}
	return res, nil
}

func spanExporter(ctx context.Context, cfg Config) (sdktrace.SpanExporter, error) {
	switch cfg.TracesExporter {
	case ExporterOTLP, "":
		var opts []otlptracehttp.Option
		if cfg.Endpoint != "" {
			opts = append(opts, otlptracehttp.WithEndpointURL(cfg.Endpoint+"/v1/traces"))
		}
		return otlptracehttp.New(ctx, opts...)
	case ExporterConsole:
		return stdouttrace.New(stdouttrace.WithPrettyPrint())
	case ExporterNone:
		return nil, nil
	}
	return nil, fmt.Errorf("otel: unknown traces exporter %q (want otlp, console or none)", cfg.TracesExporter)
}

func metricReader(ctx context.Context, cfg Config) (sdkmetric.Reader, error) {
	var exp sdkmetric.Exporter
	var err error
	switch cfg.MetricsExporter {
	case ExporterOTLP, "":
		var opts []otlpmetrichttp.Option
		if cfg.Endpoint != "" {
			opts = append(opts, otlpmetrichttp.WithEndpointURL(cfg.Endpoint+"/v1/metrics"))
		}
		exp, err = otlpmetrichttp.New(ctx, opts...)
	case ExporterConsole:
		exp, err = stdoutmetric.New(stdoutmetric.WithPrettyPrint())
	case ExporterNone:
		return nil, nil
	default:
		return nil, fmt.Errorf("otel: unknown metrics exporter %q (want otlp, console or none)", cfg.MetricsExporter)
	}
	if err != nil {
		return nil, err
	}
	return sdkmetric.NewPeriodicReader(exp), nil
}

// Shutdown flushes buffered spans and metrics and stops the providers.
// Register it as the app's first stop hook, so it runs last, after every
// component has stopped and ended its spans:
//
//	a.OnStop("otel", tel.Shutdown)
func (t *Telemetry) Shutdown(ctx context.Context) error {
	return errors.Join(t.TracerProvider.Shutdown(ctx), t.MeterProvider.Shutdown(ctx))
}

// LogHandler wraps h so that records logged with a context that holds a
// span get its trace_id and span_id, which link logs to traces in most
// backends. Use it around the handler of the service logger:
//
//	log = slog.New(otelkit.LogHandler(log.Handler()))
func LogHandler(h slog.Handler) slog.Handler { return logHandler{h} }

type logHandler struct{ slog.Handler }

func (h logHandler) Handle(ctx context.Context, r slog.Record) error {
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		r.AddAttrs(slog.String("trace_id", sc.TraceID().String()), slog.String("span_id", sc.SpanID().String()))
	}
	return h.Handler.Handle(ctx, r)
}

func (h logHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return logHandler{h.Handler.WithAttrs(attrs)}
}

func (h logHandler) WithGroup(name string) slog.Handler {
	return logHandler{h.Handler.WithGroup(name)}
}
