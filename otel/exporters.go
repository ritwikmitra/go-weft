package otel

import (
	"context"
	"fmt"
	"strings"

	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploggrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// traceExporter returns an OTLP span exporter for cfg.Endpoint over
// cfg.Protocol. Errors are WEFT1402.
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

// metricExporter returns an OTLP metric exporter for cfg.Endpoint over
// cfg.Protocol. Errors are WEFT1402.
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

// logExporter returns an OTLP log exporter for cfg.Endpoint over
// cfg.Protocol. Errors are WEFT1402.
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
	switch {
	case strings.HasPrefix(e, "http://"), strings.HasPrefix(e, "https://"):
		return e
	case cfg.Insecure:
		return "http://" + e
	}
	return "https://" + e
}
