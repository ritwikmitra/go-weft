// Package middleware provides the default middleware for every weft service:
// panic recovery, request logging and timeouts. Each one works on both HTTP
// and gRPC.
package middleware

import (
	"context"
	"fmt"
	"log/slog"
	"runtime"
	"time"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/transport"
)

// Recovery turns a panic into an INTERNAL error and logs the stack.
func Recovery(logger *slog.Logger) weft.Middleware {
	return func(next weft.Handler) weft.Handler {
		return func(ctx context.Context, req any) (reply any, err error) {
			defer func() {
				if r := recover(); r != nil {
					buf := make([]byte, 16<<10)
					buf = buf[:runtime.Stack(buf, false)]
					logger.LogAttrs(ctx, slog.LevelError, "panic recovered (WEFT1203)",
						slog.String("operation", operation(ctx)),
						slog.String("panic", fmt.Sprint(r)),
						slog.String("stack", string(buf)))
					reply, err = nil, weft.NewError(weft.CodeInternal, "PANIC", "internal error")
				}
			}()
			return next(ctx, req)
		}
	}
}

// Logging writes one log line per request with the operation, transport,
// duration and error code. Successful requests log at Debug, client errors at
// Warn and server errors at Error, so production logs stay small by default.
func Logging(logger *slog.Logger) weft.Middleware {
	return func(next weft.Handler) weft.Handler {
		return func(ctx context.Context, req any) (any, error) {
			start := time.Now()
			reply, err := next(ctx, req)
			level := slog.LevelDebug
			code := weft.CodeOf(err)
			switch code {
			case weft.CodeOK:
			case weft.CodeInternal, weft.CodeUnknown, weft.CodeDataLoss, weft.CodeUnavailable, weft.CodeDeadlineExceeded:
				level = slog.LevelError
			default:
				level = slog.LevelWarn
			}
			if !logger.Enabled(ctx, level) {
				return reply, err
			}
			attrs := []slog.Attr{
				slog.String("operation", operation(ctx)),
				slog.String("kind", kind(ctx)),
				slog.String("code", code.String()),
				slog.Duration("duration", time.Since(start)),
			}
			if err != nil {
				attrs = append(attrs, slog.String("error", err.Error()))
			}
			logger.LogAttrs(ctx, level, "request", attrs...)
			return reply, err
		}
	}
}

// Timeout bounds every request with d unless the caller's deadline is
// sooner. Per-method timeouts from proto annotations arrive in milestone 3.
func Timeout(d time.Duration) weft.Middleware {
	return func(next weft.Handler) weft.Handler {
		if d <= 0 {
			return next
		}
		return func(ctx context.Context, req any) (any, error) {
			if dl, ok := ctx.Deadline(); ok && time.Until(dl) <= d {
				return next(ctx, req)
			}
			ctx, cancel := context.WithTimeout(ctx, d)
			defer cancel()
			return next(ctx, req)
		}
	}
}

// Defaults returns the default chain: Recovery, Logging, Timeout.
func Defaults(logger *slog.Logger, timeout time.Duration) []weft.Middleware {
	return []weft.Middleware{Recovery(logger), Logging(logger), Timeout(timeout)}
}

func operation(ctx context.Context) string {
	if tr, ok := transport.FromServerContext(ctx); ok {
		return tr.Operation()
	}
	return ""
}

func kind(ctx context.Context) string {
	if tr, ok := transport.FromServerContext(ctx); ok {
		return string(tr.Kind())
	}
	return ""
}
