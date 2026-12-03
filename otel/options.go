package otel

import (
	"log/slog"

	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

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
// without an endpoint. A nil reader is ignored, so an optional exporter
// that is switched off can pass nil.
func WithMetricReader(r sdkmetric.Reader) Option {
	return func(o *options) {
		if r != nil {
			o.metricReaders = append(o.metricReaders, r)
		}
	}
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
