// Package deadline bounds a request's deadline on the hot path.
package deadline

import (
	"context"
	"time"
)

func noop() {}

// Cap returns ctx with a deadline at most d from now, and the cancel
// function to defer. context.WithTimeout gives the same deadline but
// always allocates; Cap returns ctx unchanged with a no-op cancel when d is
// not positive or ctx already ends within d, so that common path does not
// allocate.
func Cap(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		return ctx, noop
	}
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) <= d {
		return ctx, noop
	}
	return context.WithTimeout(ctx, d)
}
