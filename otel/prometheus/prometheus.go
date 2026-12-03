// Package prometheus serves weft's metrics for Prometheus to scrape, for
// clusters whose Prometheus scrapes pods directly instead of receiving
// OTLP through a collector. The metrics are the same OpenTelemetry
// instruments (RED per method, runtime, cache, messaging), read by a
// second reader, so OTLP export keeps working alongside.
//
//	prom, err := prometheus.New(cfg.Prometheus)
//	tel, err := weftotel.New(ctx, cfg.Telemetry, cfg.App, weftotel.WithMetricReader(prom.Reader()))
//	adminSrv := admin.NewServer(cfg.Admin, checker, logger)
//	prom.Mount(adminSrv) // GET /metrics on the admin port
//
// With enabled: false both calls do nothing, so the scrape endpoint is a
// config switch rather than a code change.
package prometheus

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	otelprom "go.opentelemetry.io/otel/exporters/prometheus"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/ritwikmitra/go-weft/admin"
)

// Config configures the scrape endpoint; it is meant for a `prometheus:`
// section of service.yaml.
type Config struct {
	Enabled bool   `yaml:"enabled" default:"true" doc:"Serve metrics in the Prometheus format on the admin port."`
	Path    string `yaml:"path" default:"/metrics" doc:"Path of the scrape endpoint on the admin port."`
}

// Validate reports a path the admin server cannot route.
func (c *Config) Validate() error {
	if c.Enabled && !strings.HasPrefix(c.Path, "/") {
		return errors.New("prometheus.path must start with / (WEFT1402)")
	}
	return nil
}

// Exporter is the scrape endpoint and the metric reader behind it. A
// disabled Exporter has neither.
type Exporter struct {
	cfg     Config
	reader  *otelprom.Exporter
	handler http.Handler
}

// New returns an Exporter for cfg, with its own registry (Go's default
// registry is not used, so nothing registered elsewhere leaks into the
// endpoint). It fails with WEFT1402 when the reader cannot be created.
func New(cfg Config) (*Exporter, error) {
	if !cfg.Enabled {
		return &Exporter{cfg: cfg}, nil
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	reg := prometheus.NewRegistry()
	reader, err := otelprom.New(otelprom.WithRegisterer(reg))
	if err != nil {
		return nil, fmt.Errorf("weft/otel/prometheus: %w (WEFT1402)", err)
	}
	if err := reg.Register(collectors.NewBuildInfoCollector()); err != nil {
		return nil, fmt.Errorf("weft/otel/prometheus: %w (WEFT1402)", err)
	}
	handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{EnableOpenMetrics: true})
	return &Exporter{cfg: cfg, reader: reader, handler: handler}, nil
}

// Reader returns the metric reader that feeds the endpoint, for
// weftotel.WithMetricReader, or nil when disabled (WithMetricReader
// ignores nil).
func (e *Exporter) Reader() sdkmetric.Reader {
	if e.reader == nil {
		return nil
	}
	return e.reader
}

// Mount serves the endpoint on the admin server at the configured path;
// it does nothing when disabled.
func (e *Exporter) Mount(s *admin.Server) {
	if e.handler == nil {
		return
	}
	s.Handle("GET "+e.cfg.Path, e.handler)
}

// Handler returns the scrape handler, or nil when disabled, for serving
// it somewhere other than the admin server.
func (e *Exporter) Handler() http.Handler { return e.handler }
