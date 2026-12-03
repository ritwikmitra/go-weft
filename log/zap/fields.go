package zap

import (
	"log/slog"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/ritwikmitra/go-weft/internal/slogattrs"
)

// timeNow is the clock for records without a time.
var timeNow = time.Now

// group is a slog group written as a nested zap object.
type group []slog.Attr

// MarshalLogObject writes the group's members.
func (g group) MarshalLogObject(enc zapcore.ObjectEncoder) error {
	for _, f := range fields(g) {
		f.AddTo(enc)
	}
	return nil
}

// fields turns resolved attributes into typed zap fields.
func fields(attrs []slog.Attr) []zap.Field {
	out := make([]zap.Field, 0, len(attrs))
	for _, a := range attrs {
		out = append(out, field(a))
	}
	return out
}

// appendField appends a as zap fields to fs, following the slog.Handler
// rules: an empty key drops a scalar and inlines a group, and an empty
// group is dropped.
func appendField(fs []zap.Field, a slog.Attr) []zap.Field {
	a.Value = a.Value.Resolve()
	if a.Value.Kind() != slog.KindGroup {
		if a.Key == "" {
			return fs
		}
		return append(fs, field(a))
	}
	for _, c := range slogattrs.Clean(nil, a) {
		fs = append(fs, field(c))
	}
	return fs
}

// field turns one resolved attribute into a zap field of the same type.
func field(a slog.Attr) zap.Field {
	v := a.Value
	switch v.Kind() {
	case slog.KindString:
		return zap.String(a.Key, v.String())
	case slog.KindInt64:
		return zap.Int64(a.Key, v.Int64())
	case slog.KindUint64:
		return zap.Uint64(a.Key, v.Uint64())
	case slog.KindFloat64:
		return zap.Float64(a.Key, v.Float64())
	case slog.KindBool:
		return zap.Bool(a.Key, v.Bool())
	case slog.KindDuration:
		return zap.Duration(a.Key, v.Duration())
	case slog.KindTime:
		return zap.Time(a.Key, v.Time())
	case slog.KindGroup:
		return zap.Object(a.Key, group(v.Group()))
	}
	if err, ok := v.Any().(error); ok {
		return zap.NamedError(a.Key, err)
	}
	return zap.Any(a.Key, v.Any())
}

// level maps a slog level onto the zap level that includes it.
func level(l slog.Level) zapcore.Level {
	switch {
	case l < slog.LevelInfo:
		return zapcore.DebugLevel
	case l < slog.LevelWarn:
		return zapcore.InfoLevel
	case l < slog.LevelError:
		return zapcore.WarnLevel
	}
	return zapcore.ErrorLevel
}
