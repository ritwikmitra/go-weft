package weft_test

import (
	"context"
	"testing"

	"github.com/ritwikmitra/go-weft"
)

func passThrough(next weft.Handler) weft.Handler {
	return func(ctx context.Context, req any) (any, error) { return next(ctx, req) }
}

func TestChainOrder(t *testing.T) {
	var got []string
	mk := func(name string) weft.Middleware {
		return func(next weft.Handler) weft.Handler {
			return func(ctx context.Context, req any) (any, error) {
				got = append(got, name)
				return next(ctx, req)
			}
		}
	}
	h := weft.Chain(mk("a"), mk("b"), mk("c"))(func(context.Context, any) (any, error) {
		got = append(got, "h")
		return nil, nil
	})
	_, _ = h(context.Background(), nil)
	if want := "a,b,c,h"; join(got) != want {
		t.Fatalf("order = %s, want %s", join(got), want)
	}
}

// The composed chain must not allocate per request (doc §5 target).
func TestChainZeroAlloc(t *testing.T) {
	h := weft.Chain(passThrough, passThrough, passThrough, passThrough, passThrough, passThrough)(
		func(context.Context, any) (any, error) { return nil, nil })
	ctx := context.Background()
	if n := testing.AllocsPerRun(1000, func() { _, _ = h(ctx, nil) }); n != 0 {
		t.Fatalf("chain allocates %v times per call, want 0", n)
	}
}

func BenchmarkChain6(b *testing.B) {
	h := weft.Chain(passThrough, passThrough, passThrough, passThrough, passThrough, passThrough)(
		func(context.Context, any) (any, error) { return nil, nil })
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		_, _ = h(ctx, nil)
	}
}

func join(s []string) string {
	out := ""
	for i, v := range s {
		if i > 0 {
			out += ","
		}
		out += v
	}
	return out
}
