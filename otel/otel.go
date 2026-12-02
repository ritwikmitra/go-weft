// Package otel adds OpenTelemetry traces, metrics and logs to a weft service.
//
// One Middleware instruments both transports: it continues the caller's
// trace (W3C trace context and baggage), opens a server span named after the
// RPC, and records RED metrics (rate, errors, duration) as the standard
// http.server.request.duration and rpc.server.call.duration histograms, with
// exemplars linking slow buckets to traces. LogHandler adds trace_id and
// span_id to every log line and, when log export is on, sends the records to
// the collector too.
//
//	tel, err := otel.New(ctx, cfg.Telemetry, cfg.App)
//	logger := slog.New(tel.LogHandler(weft.NewLogger(cfg.App.Log, os.Stdout).Handler()))
//	mw := append([]weft.Middleware{tel.Middleware()}, middleware.Defaults(logger, timeout)...)
//	app := weft.New(cfg.App, weft.Servers(tel, admin, grpcSrv, httpSrv))  // tel first: it stops last and flushes
//
// With no endpoint configured nothing is exported, and no spans or metrics
// are recorded, but incoming trace context still propagates to logs and
// outgoing calls.
package otel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/contrib/instrumentation/runtime"
	otelapi "go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploggrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	lognoop "go.opentelemetry.io/otel/log/noop"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"

	"github.com/ritwikmitra/go-weft"
)

// ScopeName is the instrumentation scope of weft's own spans and metrics.
const ScopeName = "github.com/ritwikmitra/go-weft/otel"

// Config configures telemetry. Every field has a default; embed it in the
// service config under the `telemetry` key.
type Config struct {
	Endpoint       string        `yaml:"endpoint" doc:"OTLP collector address: host:port for grpc, host:port or URL for http. Empty disables export (trace context still propagates). weft dev sets it."`
	Protocol       string        `yaml:"protocol" default:"grpc" enum:"grpc,http" doc:"OTLP protocol."`
	Insecure       bool          `yaml:"insecure" default:"true" doc:"Send OTLP without TLS. In the mesh, mTLS comes from the mesh."`
	SampleRatio    float64       `yaml:"sample_ratio" default:"0.1" doc:"Share of new traces to sample (0 to 1). Requests whose caller sampled the trace are always sampled."`
	Traces         bool          `yaml:"traces" default:"true" doc:"Export traces."`
	Metrics        bool          `yaml:"metrics" default:"true" doc:"Export metrics."`
	Logs           bool          `yaml:"logs" default:"true" doc:"Export logs (in addition to writing them to stdout)."`
	RuntimeMetrics bool          `yaml:"runtime_metrics" default:"true" doc:"Export Go runtime metrics (GC, memory, goroutines)."`
	MetricInterval time.Duration `yaml:"metric_interval" default:"15s" doc:"How often metrics are exported."`
	FlushTimeout   time.Duration `yaml:"flush_timeout" default:"5s" doc:"Time allowed at shutdown to send buffered telemetry; after it, the rest is dropped."`
	Environment    string        `yaml:"environment" doc:"deployment.environment.name resource attribute, e.g. prod."`
}

// Telemetry owns the tracer, meter and logger providers. It implements
// weft.Server so the App flushes it on shutdown: register it first so it
// stops last.
type Telemetry struct {
	tp         trace.TracerProvider
	mp         metric.MeterProvider
	propagator propagation.TextMapPropagator
	tracer     trace.Tracer
	red        *red
	logHandler slog.Handler // nil when logs are not exported
	shutdowns  []func(context.Context) error
	flush      time.Duration
	logger     *slog.Logger
	lastErr    atomic.Int64 // unix nanos of the last export error logged
}

// Option configures New.
type Option func(*options)

type options struct {
	spanProcessors []sdktrace.SpanProcessor
	metricReaders  []sdkmetric.Reader
	logProcessors  []sdklog.Processor
	logger         *slog.Logger
	setGlobal      bool
}

// WithSpanProcessor adds a span processor, for example an in-memory exporter
// in tests. It turns trace recording on even without an endpoint.
func WithSpanProcessor(p sdktrace.SpanProcessor) Option {
	return func(o *options) { o.spanProcessors = append(o.spanProcessors, p) }
}

// WithMetricReader adds a metric reader. It turns metric recording on even
// without an endpoint.
func WithMetricReader(r sdkmetric.Reader) Option {
	return func(o *options) { o.metricReaders = append(o.metricReaders, r) }
}

// WithLogProcessor adds a log processor. It turns log export on even without
// an endpoint.
func WithLogProcessor(p sdklog.Processor) Option {
	return func(o *options) { o.logProcessors = append(o.logProcessors, p) }
}

// WithLogger sets the logger for export errors (default slog.Default()).
// Pass the service's base logger, not one wrapped by LogHandler, so export
// failures are not themselves sent to the failing collector.
func WithLogger(l *slog.Logger) Option { return func(o *options) { o.logger = l } }

// WithoutGlobal stops New from installing its providers and propagator as
// the OpenTelemetry globals. By default they are installed, so libraries
// instrumented with OpenTelemetry (database and cache clients) use them.
func WithoutGlobal() Option { return func(o *options) { o.setGlobal = false } }

// New sets up telemetry for the service described by app.
func New(ctx context.Context, cfg Config, app weft.Config, opts ...Option) (*Telemetry, error) {
	o := options{logger: slog.Default(), setGlobal: true}
	for _, opt := range opts {
		opt(&o)
	}
	if cfg.SampleRatio < 0 || cfg.SampleRatio > 1 {
		return nil, fmt.Errorf("weft/otel: sample_ratio %v is outside [0, 1] (WEFT1402)", cfg.SampleRatio)
	}
	t := &Telemetry{
		logger:     o.logger,
		flush:      cfg.FlushTimeout,
		propagator: propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}),
		tp:         tracenoop.NewTracerProvider(),
		mp:         metricnoop.NewMeterProvider(),
	}
	export := cfg.Endpoint != ""

	res, err := newResource(ctx, cfg, app)
	if err != nil {
		return nil, err
	}

	// Traces.
	if (export && cfg.Traces) || len(o.spanProcessors) > 0 {
		topts := []sdktrace.TracerProviderOption{
			sdktrace.WithResource(res),
			sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(cfg.SampleRatio))),
		}
		if export && cfg.Traces {
			exp, err := traceExporter(ctx, cfg)
			if err != nil {
				return nil, t.fail(ctx, err)
			}
			topts = append(topts, sdktrace.WithBatcher(exp))
		}
		for _, p := range o.spanProcessors {
			topts = append(topts, sdktrace.WithSpanProcessor(p))
		}
		tp := sdktrace.NewTracerProvider(topts...)
		t.tp = tp
		t.shutdowns = append(t.shutdowns, tp.Shutdown)
	}

	// Metrics.
	if (export && cfg.Metrics) || len(o.metricReaders) > 0 {
		mopts := []sdkmetric.Option{sdkmetric.WithResource(res)}
		if export && cfg.Metrics {
			exp, err := metricExporter(ctx, cfg)
			if err != nil {
				return nil, t.fail(ctx, err)
			}
			mopts = append(mopts, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exp, sdkmetric.WithInterval(cfg.MetricInterval))))
		}
		for _, r := range o.metricReaders {
			mopts = append(mopts, sdkmetric.WithReader(r))
		}
		mp := sdkmetric.NewMeterProvider(mopts...)
		t.mp = mp
		t.shutdowns = append(t.shutdowns, mp.Shutdown)
		if cfg.RuntimeMetrics {
			if err := runtime.Start(runtime.WithMeterProvider(mp)); err != nil {
				return nil, t.fail(ctx, fmt.Errorf("weft/otel: runtime metrics: %w (WEFT1402)", err))
			}
		}
	}

	// Logs.
	if (export && cfg.Logs) || len(o.logProcessors) > 0 {
		lopts := []sdklog.LoggerProviderOption{sdklog.WithResource(res)}
		if export && cfg.Logs {
			exp, err := logExporter(ctx, cfg)
			if err != nil {
				return nil, t.fail(ctx, err)
			}
			lopts = append(lopts, sdklog.WithProcessor(sdklog.NewBatchProcessor(exp)))
		}
		for _, p := range o.logProcessors {
			lopts = append(lopts, sdklog.WithProcessor(p))
		}
		lp := sdklog.NewLoggerProvider(lopts...)
		t.logHandler = otelslog.NewHandler(ScopeName, otelslog.WithLoggerProvider(lp))
		t.shutdowns = append(t.shutdowns, lp.Shutdown)
		if o.setGlobal {
			otelapi.SetLoggerProvider(lp)
		}
	} else if o.setGlobal {
		otelapi.SetLoggerProvider(lognoop.NewLoggerProvider())
	}

	t.tracer = t.tp.Tracer(ScopeName)
	if t.red, err = newRED(t.mp.Meter(ScopeName)); err != nil {
		return nil, t.fail(ctx, err)
	}
	if o.setGlobal {
		otelapi.SetTracerProvider(t.tp)
		otelapi.SetMeterProvider(t.mp)
		otelapi.SetTextMapPropagator(t.propagator)
		otelapi.SetErrorHandler(otelapi.ErrorHandlerFunc(t.handleError))
	}
	return t, nil
}

func newResource(ctx context.Context, cfg Config, app weft.Config) (*resource.Resource, error) {
	attrs := []resource.Option{
		resource.WithFromEnv(), // OTEL_RESOURCE_ATTRIBUTES, OTEL_SERVICE_NAME
		resource.WithTelemetrySDK(),
		resource.WithHost(),
	}
	kv := []resource.Option{}
	if app.Name != "" {
		kv = append(kv, resource.WithAttributes(semconv.ServiceName(app.Name)))
	}
	if app.Version != "" {
		kv = append(kv, resource.WithAttributes(semconv.ServiceVersion(app.Version)))
	}
	if cfg.Environment != "" {
		kv = append(kv, resource.WithAttributes(semconv.DeploymentEnvironmentNameKey.String(cfg.Environment)))
	}
	// Explicit config wins over the environment, which wins over SDK defaults.
	res, err := resource.New(ctx, append(attrs, kv...)...)
	if err != nil && !errors.Is(err, resource.ErrPartialResource) && !errors.Is(err, resource.ErrSchemaURLConflict) {
		return nil, fmt.Errorf("weft/otel: resource: %w (WEFT1402)", err)
	}
	return res, nil
}

// fail shuts down whatever New already started and returns err.
func (t *Telemetry) fail(ctx context.Context, err error) error {
	_ = t.Stop(ctx)
	return err
}

func traceExporter(ctx context.Context, cfg Config) (sdktrace.SpanExporter, error) {
	var (
		exp sdktrace.SpanExporter
		err error
	)
	if cfg.Protocol == "http" {
		o := []otlptracehttp.Option{otlptracehttp.WithEndpointURL(endpointURL(cfg))}
		exp, err = otlptracehttp.New(ctx, o...)
	} else {
		o := []otlptracegrpc.Option{otlptracegrpc.WithEndpoint(cfg.Endpoint)}
		if cfg.Insecure {
			o = append(o, otlptracegrpc.WithInsecure())
		}
		exp, err = otlptracegrpc.New(ctx, o...)
	}
	if err != nil {
		return nil, fmt.Errorf("weft/otel: trace exporter for %q: %w (WEFT1402)", cfg.Endpoint, err)
	}
	return exp, nil
}

func metricExporter(ctx context.Context, cfg Config) (sdkmetric.Exporter, error) {
	var (
		exp sdkmetric.Exporter
		err error
	)
	if cfg.Protocol == "http" {
		exp, err = otlpmetrichttp.New(ctx, otlpmetrichttp.WithEndpointURL(endpointURL(cfg)))
	} else {
		o := []otlpmetricgrpc.Option{otlpmetricgrpc.WithEndpoint(cfg.Endpoint)}
		if cfg.Insecure {
			o = append(o, otlpmetricgrpc.WithInsecure())
		}
		exp, err = otlpmetricgrpc.New(ctx, o...)
	}
	if err != nil {
		return nil, fmt.Errorf("weft/otel: metric exporter for %q: %w (WEFT1402)", cfg.Endpoint, err)
	}
	return exp, nil
}

func logExporter(ctx context.Context, cfg Config) (sdklog.Exporter, error) {
	var (
		exp sdklog.Exporter
		err error
	)
	if cfg.Protocol == "http" {
		exp, err = otlploghttp.New(ctx, otlploghttp.WithEndpointURL(endpointURL(cfg)))
	} else {
		o := []otlploggrpc.Option{otlploggrpc.WithEndpoint(cfg.Endpoint)}
		if cfg.Insecure {
			o = append(o, otlploggrpc.WithInsecure())
		}
		exp, err = otlploggrpc.New(ctx, o...)
	}
	if err != nil {
		return nil, fmt.Errorf("weft/otel: log exporter for %q: %w (WEFT1402)", cfg.Endpoint, err)
	}
	return exp, nil
}

// endpointURL turns "host:port" into a URL for the OTLP/HTTP exporters,
// which then append the per-signal path (/v1/traces and so on).
func endpointURL(cfg Config) string {
	e := cfg.Endpoint
	if len(e) >= 7 && (e[:7] == "http://" || (len(e) >= 8 && e[:8] == "https://")) {
		return e
	}
	if cfg.Insecure {
		return "http://" + e
	}
	return "https://" + e
}

// handleError logs export failures at most once a minute, so an unreachable
// collector does not flood the logs.
func (t *Telemetry) handleError(err error) {
	now := time.Now().UnixNano()
	last := t.lastErr.Load()
	if now-last < int64(time.Minute) || !t.lastErr.CompareAndSwap(last, now) {
		return
	}
	t.logger.LogAttrs(context.Background(), slog.LevelWarn, "telemetry export failed (WEFT1401)",
		slog.String("error", err.Error()))
}

// TracerProvider returns the tracer provider (a no-op one when traces are off).
func (t *Telemetry) TracerProvider() trace.TracerProvider { return t.tp }

// MeterProvider returns the meter provider (a no-op one when metrics are off).
func (t *Telemetry) MeterProvider() metric.MeterProvider { return t.mp }

// Propagator returns the W3C trace context and baggage propagator.
func (t *Telemetry) Propagator() propagation.TextMapPropagator { return t.propagator }

// HTTPTransport wraps base (nil means http.DefaultTransport) so outgoing
// requests carry trace context and get client spans and metrics.
func (t *Telemetry) HTTPTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return otelhttp.NewTransport(base,
		otelhttp.WithTracerProvider(t.tp), otelhttp.WithMeterProvider(t.mp), otelhttp.WithPropagators(t.propagator))
}

// GRPCClient returns a dial option that makes outgoing gRPC calls carry
// trace context and get client spans and metrics:
//
//	conn, err := wgrpc.NewClient("dns:///orders:9090", tel.GRPCClient())
func (t *Telemetry) GRPCClient() grpc.DialOption {
	return grpc.WithStatsHandler(otelgrpc.NewClientHandler(
		otelgrpc.WithTracerProvider(t.tp), otelgrpc.WithMeterProvider(t.mp), otelgrpc.WithPropagators(t.propagator)))
}

// Start blocks until ctx is done; telemetry runs in the background.
func (t *Telemetry) Start(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

// Stop flushes and shuts down every provider in parallel, within
// Config.FlushTimeout. A collector that cannot be reached does not fail the
// shutdown: the loss is logged (WEFT1401) and Stop returns nil.
func (t *Telemetry) Stop(ctx context.Context) error {
	if t.flush > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, t.flush)
		defer cancel()
	}
	errs := make([]error, len(t.shutdowns))
	var wg sync.WaitGroup
	for i, shutdown := range t.shutdowns {
		wg.Go(func() { errs[i] = shutdown(ctx) })
	}
	wg.Wait()
	t.shutdowns = nil
	if err := errors.Join(errs...); err != nil {
		t.logger.LogAttrs(ctx, slog.LevelWarn, "telemetry not flushed at shutdown (WEFT1401)", slog.String("error", err.Error()))
	}
	return nil
}
