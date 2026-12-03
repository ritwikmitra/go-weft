// Package zerolog writes weft's slog logs through zerolog. Services keep
// using *slog.Logger; only the handler changes.
//
//	base := weftzerolog.NewLogger(cfg.App.Log, os.Stdout) // instead of weft.NewLogger
//
// zerolog names its fields "time", "level" and "message", and writes
// levels in lower case ("info"); weft.NewLogger writes "msg" and "INFO".
package zerolog

import (
	"context"
	"io"
	"log/slog"

	"github.com/rs/zerolog"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/internal/slogattrs"
)

// NewLogger builds a slog.Logger from cfg, like weft.NewLogger, that
// writes JSON (or, for format text, zerolog's console output) to w.
func NewLogger(cfg weft.LogConfig, w io.Writer) *slog.Logger {
	if cfg.TextFormat() {
		w = zerolog.ConsoleWriter{Out: w}
	}
	return slog.New(NewHandler(zerolog.New(w).Level(level(cfg.SlogLevel()))))
}

// Handler is a slog.Handler that writes through a zerolog.Logger.
type Handler struct {
	log   zerolog.Logger
	state slogattrs.State
}

// NewHandler returns a Handler writing to log, with log's level, writer
// and fields.
func NewHandler(log zerolog.Logger) *Handler { return &Handler{log: log} }

// Unwrap returns the zerolog logger, with the attributes added through
// WithAttrs before any group.
func (h *Handler) Unwrap() zerolog.Logger { return h.log }

// Enabled reports whether the logger writes records at l.
func (h *Handler) Enabled(_ context.Context, l slog.Level) bool {
	zl := level(l)
	return zl >= h.log.GetLevel() && zl >= zerolog.GlobalLevel()
}

// Handle writes r as one zerolog event.
func (h *Handler) Handle(_ context.Context, r slog.Record) error {
	e := h.log.WithLevel(level(r.Level))
	if !r.Time.IsZero() {
		e = e.Time(zerolog.TimestampFieldName, r.Time)
	}
	if h.state.Grouped() {
		write(e, h.state.Nest(r))
	} else {
		r.Attrs(func(a slog.Attr) bool {
			writeAttr(e, a)
			return true
		})
	}
	e.Msg(r.Message)
	return nil
}

// WithAttrs returns a Handler that adds as to every record. Before any
// group they become zerolog context fields, written once.
func (h *Handler) WithAttrs(as []slog.Attr) slog.Handler {
	if h.state.Grouped() {
		return &Handler{log: h.log, state: h.state.WithAttrs(as)}
	}
	var clean []slog.Attr
	for _, a := range as {
		clean = slogattrs.Clean(clean, a)
	}
	return &Handler{log: h.log.With().Fields(fields(clean)).Logger()}
}

// WithGroup returns a Handler that nests later attributes under name.
func (h *Handler) WithGroup(name string) slog.Handler {
	return &Handler{log: h.log, state: h.state.WithGroup(name)}
}

// group is a slog group written as a nested zerolog object.
type group []slog.Attr

// MarshalZerologObject writes the group's members.
func (g group) MarshalZerologObject(e *zerolog.Event) { write(e, g) }

// write adds resolved attributes to e.
func write(e *zerolog.Event, attrs []slog.Attr) {
	for _, a := range attrs {
		writeAttr(e, a)
	}
}

// writeAttr adds one attribute to e with zerolog's typed method for its
// kind, following the slog.Handler rules for empty keys and groups.
func writeAttr(e *zerolog.Event, a slog.Attr) {
	a.Value = a.Value.Resolve()
	v := a.Value
	if a.Key == "" && v.Kind() != slog.KindGroup {
		return
	}
	switch v.Kind() {
	case slog.KindGroup:
		cleaned := slogattrs.Clean(nil, a) // nothing, the group, or its members when inlined
		if a.Key == "" {
			write(e, cleaned)
		} else if len(cleaned) == 1 {
			e.Object(a.Key, group(cleaned[0].Value.Group()))
		}
	case slog.KindString:
		e.Str(a.Key, v.String())
	case slog.KindInt64:
		e.Int64(a.Key, v.Int64())
	case slog.KindUint64:
		e.Uint64(a.Key, v.Uint64())
	case slog.KindFloat64:
		e.Float64(a.Key, v.Float64())
	case slog.KindBool:
		e.Bool(a.Key, v.Bool())
	case slog.KindDuration:
		e.Dur(a.Key, v.Duration())
	case slog.KindTime:
		e.Time(a.Key, v.Time())
	default:
		if err, ok := v.Any().(error); ok {
			e.AnErr(a.Key, err)
			return
		}
		e.Interface(a.Key, v.Any())
	}
}

// fields turns resolved attributes into zerolog's key, value list, for
// the context fields WithAttrs adds once.
func fields(attrs []slog.Attr) []any {
	out := make([]any, 0, 2*len(attrs))
	for _, a := range attrs {
		if a.Value.Kind() == slog.KindGroup {
			out = append(out, a.Key, group(a.Value.Group()))
			continue
		}
		out = append(out, a.Key, a.Value.Any())
	}
	return out
}

// level maps a slog level onto the zerolog level that includes it.
func level(l slog.Level) zerolog.Level {
	switch {
	case l < slog.LevelDebug:
		return zerolog.TraceLevel
	case l < slog.LevelInfo:
		return zerolog.DebugLevel
	case l < slog.LevelWarn:
		return zerolog.InfoLevel
	case l < slog.LevelError:
		return zerolog.WarnLevel
	}
	return zerolog.ErrorLevel
}
