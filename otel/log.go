package otel

import (
	"context"
	"log/slog"

	"go.opentelemetry.io/otel/trace"
)

// LogHandler wraps next so every record logged with a context that carries a
// span gets trace_id and span_id attributes. When log export is on, records
// are also sent to the collector; the level of next decides what is logged
// on both.
//
//	logger := slog.New(tel.LogHandler(weft.NewLogger(cfg.App.Log, os.Stdout).Handler()))
func (t *Telemetry) LogHandler(next slog.Handler) slog.Handler {
	return &logHandler{next: next, export: t.logHandler}
}

type logHandler struct {
	next   slog.Handler
	export slog.Handler // nil when logs are not exported
}

func (h *logHandler) Enabled(ctx context.Context, l slog.Level) bool { return h.next.Enabled(ctx, l) }

func (h *logHandler) Handle(ctx context.Context, r slog.Record) error {
	if h.export != nil {
		// The bridge reads the trace context from ctx itself. An export
		// failure must not lose the stdout line, so its error is dropped
		// (export errors reach the OpenTelemetry error handler).
		_ = h.export.Handle(ctx, r.Clone())
	}
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		r = r.Clone()
		r.AddAttrs(slog.String("trace_id", sc.TraceID().String()), slog.String("span_id", sc.SpanID().String()))
	}
	return h.next.Handle(ctx, r)
}

func (h *logHandler) WithAttrs(as []slog.Attr) slog.Handler {
	c := &logHandler{next: h.next.WithAttrs(as)}
	if h.export != nil {
		c.export = h.export.WithAttrs(as)
	}
	return c
}

func (h *logHandler) WithGroup(name string) slog.Handler {
	c := &logHandler{next: h.next.WithGroup(name)}
	if h.export != nil {
		c.export = h.export.WithGroup(name)
	}
	return c
}
