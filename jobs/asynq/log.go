package asynq

import (
	"context"
	"fmt"
	"log/slog"
	"os"
)

// slogLogger is an asynq.Logger writing to a slog.Logger.
type slogLogger struct{ l *slog.Logger }

func (s slogLogger) Debug(args ...any) { s.log(slog.LevelDebug, args) }
func (s slogLogger) Info(args ...any)  { s.log(slog.LevelInfo, args) }
func (s slogLogger) Warn(args ...any)  { s.log(slog.LevelWarn, args) }
func (s slogLogger) Error(args ...any) { s.log(slog.LevelError, args) }

// Fatal logs at error level and exits, as asynq's Logger contract requires.
func (s slogLogger) Fatal(args ...any) {
	s.log(slog.LevelError, args)
	os.Exit(1)
}

func (s slogLogger) log(level slog.Level, args []any) {
	s.l.LogAttrs(context.Background(), level, fmt.Sprint(args...), slog.String("component", "asynq"))
}
