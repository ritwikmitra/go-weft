// Package zap writes weft's slog logs through zap. Services keep using
// *slog.Logger; only the handler changes.
//
//	base := weftzap.NewLogger(cfg.App.Log, os.Stdout) // instead of weft.NewLogger
//	base := slog.New(weftzap.NewHandler(existing.Core())) // or your own zap setup
//
// NewLogger names fields and writes levels as weft.NewLogger does ("time",
// "level", "msg", "INFO"), so log queries work with either.
package zap

import (
	"context"
	"io"
	"log/slog"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/internal/slogattrs"
)

// NewLogger builds a slog.Logger from cfg, like weft.NewLogger, that
// writes JSON (or, for format text, zap's console output) to w.
func NewLogger(cfg weft.LogConfig, w io.Writer) *slog.Logger {
	enc := zapcore.EncoderConfig{
		TimeKey:        slog.TimeKey,
		LevelKey:       slog.LevelKey,
		MessageKey:     slog.MessageKey,
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeTime:     zapcore.RFC3339NanoTimeEncoder,
		EncodeLevel:    zapcore.CapitalLevelEncoder,
		EncodeDuration: zapcore.NanosDurationEncoder,
	}
	encoder := zapcore.NewJSONEncoder(enc)
	if cfg.TextFormat() {
		encoder = zapcore.NewConsoleEncoder(enc)
	}
	return slog.New(NewHandler(zapcore.NewCore(encoder, zapcore.AddSync(w), level(cfg.SlogLevel()))))
}

// Handler is a slog.Handler that writes to a zapcore.Core.
type Handler struct {
	core  zapcore.Core
	state slogattrs.State
}

// NewHandler returns a Handler writing to core, with its level, encoder
// and fields.
func NewHandler(core zapcore.Core) *Handler { return &Handler{core: core} }

// Unwrap returns a zap logger on the handler's core, with the attributes
// added through WithAttrs before any group.
func (h *Handler) Unwrap() *zap.Logger { return zap.New(h.core) }

// Enabled reports whether the core writes records at l.
func (h *Handler) Enabled(_ context.Context, l slog.Level) bool { return h.core.Enabled(level(l)) }

// Handle writes r as one zap entry. zap always writes a time; a record
// without one gets the current time.
func (h *Handler) Handle(_ context.Context, r slog.Record) error {
	ce := h.core.Check(zapcore.Entry{Level: level(r.Level), Time: r.Time, Message: r.Message}, nil)
	if ce == nil {
		return nil
	}
	if ce.Time.IsZero() {
		ce.Time = timeNow()
	}
	if h.state.Grouped() {
		ce.Write(fields(h.state.Nest(r))...)
		return nil
	}
	fs := make([]zap.Field, 0, r.NumAttrs())
	r.Attrs(func(a slog.Attr) bool {
		fs = appendField(fs, a)
		return true
	})
	ce.Write(fs...)
	return nil
}

// WithAttrs returns a Handler that adds as to every record. Before any
// group they become core fields, encoded once.
func (h *Handler) WithAttrs(as []slog.Attr) slog.Handler {
	if h.state.Grouped() {
		return &Handler{core: h.core, state: h.state.WithAttrs(as)}
	}
	var clean []slog.Attr
	for _, a := range as {
		clean = slogattrs.Clean(clean, a)
	}
	return &Handler{core: h.core.With(fields(clean))}
}

// WithGroup returns a Handler that nests later attributes under name.
func (h *Handler) WithGroup(name string) slog.Handler {
	return &Handler{core: h.core, state: h.state.WithGroup(name)}
}
