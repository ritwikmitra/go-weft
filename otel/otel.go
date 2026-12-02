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
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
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

// fail shuts down whatever New already started and returns err.
func (t *Telemetry) fail(ctx context.Context, err error) error {
	_ = t.Stop(ctx)
	return err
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
