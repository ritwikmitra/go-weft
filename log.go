package weft

import (
	"io"
	"log/slog"
	"strings"
)

// NewLogger builds a slog.Logger from LogConfig. JSON is the default format;
// text is easier to read locally. weft/log/zap and weft/log/zerolog build
// the same logger on those libraries.
func NewLogger(cfg LogConfig, w io.Writer) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.SlogLevel()}
	if cfg.TextFormat() {
		return slog.New(slog.NewTextHandler(w, opts))
	}
	return slog.New(slog.NewJSONHandler(w, opts))
}

// SlogLevel returns the configured minimum level; an unknown name means
// info.
func (c LogConfig) SlogLevel() slog.Level {
	switch strings.ToLower(c.Level) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	}
	return slog.LevelInfo
}

// TextFormat reports whether logs are human-readable text rather than JSON.
func (c LogConfig) TextFormat() bool { return strings.EqualFold(c.Format, "text") }
