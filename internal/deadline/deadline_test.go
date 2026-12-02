package deadline

import (
	"context"
	"testing"
	"time"
)

func TestCap(t *testing.T) {
	short, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	for name, tc := range map[string]struct {
		parent context.Context
		d      time.Duration
		keep   bool
	}{
		"no deadline":       {context.Background(), time.Second, false},
		"sooner deadline":   {short, time.Second, true},
		"later deadline":    {short, time.Millisecond, false},
		"zero is no bound":  {context.Background(), 0, true},
		"negative no bound": {context.Background(), -time.Second, true},
	} {
		ctx, cancel := Cap(tc.parent, tc.d)
		if got := ctx == tc.parent; got != tc.keep {
			t.Errorf("%s: kept parent=%v, want %v", name, got, tc.keep)
		}
		if !tc.keep {
			if dl, _ := ctx.Deadline(); time.Until(dl) > tc.d {
				t.Errorf("%s: deadline %v beyond %v", name, time.Until(dl), tc.d)
			}
		}
		cancel()
	}
}

func TestCapKeepDoesNotAllocate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if n := testing.AllocsPerRun(100, func() { _, c := Cap(ctx, time.Hour); c() }); n != 0 {
		t.Fatalf("%v allocs", n)
	}
}
