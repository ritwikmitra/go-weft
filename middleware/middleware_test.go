package middleware_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/middleware"
)

func TestRecovery(t *testing.T) {
	var buf bytes.Buffer
	h := middleware.Recovery(slog.New(slog.NewJSONHandler(&buf, nil)))(func(context.Context, any) (any, error) {
		panic("boom")
	})
	_, err := h(context.Background(), nil)
	if weft.CodeOf(err) != weft.CodeInternal {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(buf.String(), "WEFT1203") || !strings.Contains(buf.String(), "boom") {
		t.Fatalf("panic not logged: %s", buf.String())
	}
}

func TestTimeout(t *testing.T) {
	h := middleware.Timeout(10 * time.Millisecond)(func(ctx context.Context, _ any) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	start := time.Now()
	_, err := h(context.Background(), nil)
	if weft.CodeOf(err) != weft.CodeDeadlineExceeded || time.Since(start) > time.Second {
		t.Fatalf("err = %v after %s", err, time.Since(start))
	}
}

func TestLoggingLevels(t *testing.T) {
	var buf bytes.Buffer
	l := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ok := middleware.Logging(l)(func(context.Context, any) (any, error) { return nil, nil })
	_, _ = ok(context.Background(), nil)
	if buf.Len() != 0 {
		t.Fatalf("success logged at info: %s", buf.String())
	}
	bad := middleware.Logging(l)(func(context.Context, any) (any, error) {
		return nil, weft.NewError(weft.CodeNotFound, "", "x")
	})
	_, _ = bad(context.Background(), nil)
	if !strings.Contains(buf.String(), `"level":"WARN"`) || !strings.Contains(buf.String(), "NOT_FOUND") {
		t.Fatalf("client error not logged at warn: %s", buf.String())
	}
}

func BenchmarkDefaults(b *testing.B) {
	l := slog.New(slog.NewJSONHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelInfo}))
	h := weft.Chain(middleware.Defaults(l, time.Second)...)(func(context.Context, any) (any, error) { return nil, nil })
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		_, _ = h(ctx, nil)
	}
}
