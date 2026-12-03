package otel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/contrib/instrumentation/runtime"
	otelapi "go.opentelemetry.io/otel"
	lognoop "go.opentelemetry.io/otel/log/noop"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/ritwikmitra/go-weft"
)

// New sets up telemetry for the service described by app. Each signal
// (traces, metrics, logs) is recorded when it is exported to cfg.Endpoint or
// an option adds a processor or reader for it; otherwise its provider is a
// no-op. Unless WithoutGlobal is passed, the providers and propagator
// become the OpenTelemetry globals. Errors (WEFT1402) come from an invalid
// sample_ratio or an exporter that cannot be built; anything already
// started is shut down first.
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
	res, err := newResource(ctx, cfg, app)
	if err != nil {
		return nil, err
	}
	s := setup{cfg: cfg, o: o, res: res}
	for _, start := range []func(*Telemetry, context.Context, setup) error{(*Telemetry).startTraces, (*Telemetry).startMetrics, (*Telemetry).startLogs} {
		if err := start(t, ctx, s); err != nil {
			return nil, t.fail(ctx, err)
		}
	}
	t.tracer = t.tp.Tracer(ScopeName)
	if t.red, err = newRED(t.mp.Meter(ScopeName)); err != nil {
		return nil, t.fail(ctx, err)
	}
	if o.setGlobal {
		t.installGlobals()
	}
	return t, nil
}

// setup is what each signal's provider is built from.
type setup struct {
	cfg Config
	o   options
	res *resource.Resource
}

// exports reports whether signal (cfg.Traces, cfg.Metrics or cfg.Logs) is
// sent to the collector.
func (s setup) exports(signal bool) bool { return s.cfg.Endpoint != "" && signal }

// startTraces installs a sampling tracer provider when traces are exported
// or a span processor was added.
func (t *Telemetry) startTraces(ctx context.Context, s setup) error {
	if !s.exports(s.cfg.Traces) && len(s.o.spanProcessors) == 0 {
		return nil
	}
	opts := []sdktrace.TracerProviderOption{
		sdktrace.WithResource(s.res),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(s.cfg.SampleRatio))),
	}
	if s.exports(s.cfg.Traces) {
		exp, err := traceExporter(ctx, s.cfg)
		if err != nil {
			return err
		}
		opts = append(opts, sdktrace.WithBatcher(exp))
	}
	for _, p := range s.o.spanProcessors {
		opts = append(opts, sdktrace.WithSpanProcessor(p))
	}
	tp := sdktrace.NewTracerProvider(opts...)
	t.tp = tp
	t.shutdowns = append(t.shutdowns, tp.Shutdown)
	return nil
}

// startMetrics installs a meter provider, and Go runtime metrics if
// enabled, when metrics are exported or a reader was added.
func (t *Telemetry) startMetrics(ctx context.Context, s setup) error {
	if !s.exports(s.cfg.Metrics) && len(s.o.metricReaders) == 0 {
		return nil
	}
	opts := []sdkmetric.Option{sdkmetric.WithResource(s.res)}
	if s.exports(s.cfg.Metrics) {
		exp, err := metricExporter(ctx, s.cfg)
		if err != nil {
			return err
		}
		opts = append(opts, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exp, sdkmetric.WithInterval(s.cfg.MetricInterval))))
	}
	for _, r := range s.o.metricReaders {
		opts = append(opts, sdkmetric.WithReader(r))
	}
	mp := sdkmetric.NewMeterProvider(opts...)
	t.mp = mp
	t.shutdowns = append(t.shutdowns, mp.Shutdown)
	if !s.cfg.RuntimeMetrics {
		return nil
	}
	if err := runtime.Start(runtime.WithMeterProvider(mp)); err != nil {
		return fmt.Errorf("weft/otel: runtime metrics: %w (WEFT1402)", err)
	}
	return nil
}

// startLogs installs a logger provider and the slog bridge when logs are
// exported or a processor was added. Otherwise the global logger provider
// (if globals are set) is a no-op, so libraries do not buffer records.
func (t *Telemetry) startLogs(ctx context.Context, s setup) error {
	if !s.exports(s.cfg.Logs) && len(s.o.logProcessors) == 0 {
		if s.o.setGlobal {
			otelapi.SetLoggerProvider(lognoop.NewLoggerProvider())
		}
		return nil
	}
	opts := []sdklog.LoggerProviderOption{sdklog.WithResource(s.res)}
	if s.exports(s.cfg.Logs) {
		exp, err := logExporter(ctx, s.cfg)
		if err != nil {
			return err
		}
		opts = append(opts, sdklog.WithProcessor(sdklog.NewBatchProcessor(exp)))
	}
	for _, p := range s.o.logProcessors {
		opts = append(opts, sdklog.WithProcessor(p))
	}
	lp := sdklog.NewLoggerProvider(opts...)
	t.logHandler = otelslog.NewHandler(ScopeName, otelslog.WithLoggerProvider(lp))
	t.shutdowns = append(t.shutdowns, lp.Shutdown)
	if s.o.setGlobal {
		otelapi.SetLoggerProvider(lp)
	}
	return nil
}

// installGlobals makes t's providers, propagator and error handler the
// OpenTelemetry globals.
func (t *Telemetry) installGlobals() {
	otelapi.SetTracerProvider(t.tp)
	otelapi.SetMeterProvider(t.mp)
	otelapi.SetTextMapPropagator(t.propagator)
	otelapi.SetErrorHandler(otelapi.ErrorHandlerFunc(t.handleError))
}

// newResource describes the service. Later sources win: the defaults
// (a service.instance.id of host name and process ID, SDK and host
// attributes), then OTEL_RESOURCE_ATTRIBUTES and OTEL_SERVICE_NAME, then
// name and version from app and the environment from cfg. Partial results
// are accepted; other errors are WEFT1402.
func newResource(ctx context.Context, cfg Config, app weft.Config) (*resource.Resource, error) {
	attrs := []resource.Option{
		resource.WithAttributes(semconv.ServiceInstanceID(defaultInstanceID())),
		resource.WithTelemetrySDK(),
		resource.WithHost(),
		resource.WithFromEnv(), // OTEL_RESOURCE_ATTRIBUTES, OTEL_SERVICE_NAME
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
	res, err := resource.New(ctx, append(attrs, kv...)...)
	if err != nil && !errors.Is(err, resource.ErrPartialResource) && !errors.Is(err, resource.ErrSchemaURLConflict) {
		return nil, fmt.Errorf("weft/otel: resource: %w (WEFT1402)", err)
	}
	return res, nil
}

// defaultInstanceID tells the replicas of a service apart in metrics:
// Prometheus turns service.instance.id into the instance label, and
// replicas sharing one would overwrite each other's series. In Kubernetes
// the host name is the pod name; the process ID separates processes on one
// machine.
func defaultInstanceID() string {
	host, _ := os.Hostname()
	return fmt.Sprintf("%s-%d", host, os.Getpid())
}
