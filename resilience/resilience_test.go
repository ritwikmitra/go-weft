package resilience_test

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/config"
	"github.com/ritwikmitra/go-weft/resilience"
	"github.com/ritwikmitra/go-weft/resilience/shed"
	"github.com/ritwikmitra/go-weft/transport"
)

type tr struct{ op string }

func (t tr) Kind() transport.Kind            { return transport.KindGRPC }
func (t tr) Operation() string               { return t.op }
func (t tr) RequestHeader() transport.Header { return http.Header{} }
func (t tr) ReplyHeader() transport.Header   { return http.Header{} }

func ctxFor(op string) context.Context {
	return transport.NewServerContext(context.Background(), tr{op})
}

func defaults(t testing.TB) resilience.Config {
	t.Helper()
	var c resilience.Config
	if err := config.ApplyDefaults(&c); err != nil {
		t.Fatal(err)
	}
	c.Retry.BaseBackoff = time.Millisecond
	return c
}

func reason(err error) string { return weft.FromError(err).Reason }

func TestTimeouts(t *testing.T) {
	cfg := defaults(t) // 1s default
	mw := resilience.Server(cfg, resilience.Methods(resilience.Policies{
		"/s.S/Slow": {Timeout: 5 * time.Second},
		"/s.S/Fast": {Timeout: 50 * time.Millisecond},
	}))
	left := func(op string) time.Duration {
		var d time.Duration
		_, _ = mw(func(ctx context.Context, _ any) (any, error) {
			dl, _ := ctx.Deadline()
			d = time.Until(dl)
			return nil, nil
		})(ctxFor(op), nil)
		return d
	}
	if d := left("/s.S/Slow"); d < 4*time.Second {
		t.Fatalf("method timeout did not override the 1s default: %v", d)
	}
	if d := left("/s.S/Fast"); d > 50*time.Millisecond {
		t.Fatalf("fast method deadline %v", d)
	}
	if d := left("/s.S/Other"); d > time.Second || d < 900*time.Millisecond {
		t.Fatalf("default deadline %v", d)
	}
}

func TestRateLimit(t *testing.T) {
	mw := resilience.Server(defaults(t), resilience.Methods(resilience.Policies{"/s.S/M": {RateLimit: 1, Burst: 3}}))
	h := mw(func(context.Context, any) (any, error) { return nil, nil })
	var limited int
	for range 10 {
		if _, err := h(ctxFor("/s.S/M"), nil); err != nil {
			if reason(err) != "RATE_LIMITED" || weft.CodeOf(err) != weft.CodeResourceExhausted {
				t.Fatal(err)
			}
			limited++
		}
	}
	if limited != 7 {
		t.Fatalf("limited %d of 10 with burst 3", limited)
	}
	if _, err := h(ctxFor("/s.S/Unlimited"), nil); err != nil {
		t.Fatal("other methods are limited too")
	}
}

func TestConcurrencyLimit(t *testing.T) {
	mw := resilience.Server(defaults(t), resilience.Methods(resilience.Policies{"/s.S/M": {MaxConcurrency: 2}}))
	release := make(chan struct{})
	h := mw(func(context.Context, any) (any, error) { <-release; return nil, nil })
	var wg sync.WaitGroup
	started := make(chan struct{}, 2)
	for range 2 {
		wg.Go(func() {
			started <- struct{}{}
			_, _ = h(ctxFor("/s.S/M"), nil)
		})
	}
	<-started
	<-started
	time.Sleep(20 * time.Millisecond)
	if _, err := h(ctxFor("/s.S/M"), nil); reason(err) != "CONCURRENCY_LIMITED" {
		t.Fatalf("third concurrent call: %v", err)
	}
	close(release)
	wg.Wait()
	if _, err := h(ctxFor("/s.S/M"), nil); err != nil {
		t.Fatalf("slot not released: %v", err)
	}
}

func TestSheddingSparesCriticalMethods(t *testing.T) {
	cfg := defaults(t)
	s := shed.New(cfg.Shedding, shed.CPU(func() float64 { return 1 }))
	mw := resilience.Server(cfg, resilience.Shedder(s), resilience.Methods(resilience.Policies{"/s.S/Pay": {Critical: true}}))
	block := make(chan struct{})
	h := mw(func(context.Context, any) (any, error) { <-block; return nil, nil })
	for range 5 { // fill in-flight above the (cold) estimate
		go func() { _, _ = h(ctxFor("/s.S/Busy"), nil) }()
	}
	for s.Inflight() < 2 {
		time.Sleep(time.Millisecond)
	}
	if _, err := h(ctxFor("/s.S/Other"), nil); reason(err) != "LOAD_SHED" {
		t.Fatalf("not shed: %v", err)
	}
	done := make(chan error, 1)
	go func() { _, err := h(ctxFor("/s.S/Pay"), nil); done <- err }()
	close(block)
	if err := <-done; err != nil {
		t.Fatalf("critical method shed: %v", err)
	}
}

func TestClientRetriesOnlyIdempotent(t *testing.T) {
	c := resilience.NewClient("orders", defaults(t), resilience.Policies{"/o.O/Get": {Idempotent: true}})
	for op, want := range map[string]int{"/o.O/Get": 3, "/o.O/Create": 1} {
		n := 0
		err := c.Call(context.Background(), op, func(context.Context) error {
			n++
			return weft.NewError(weft.CodeUnavailable, "", "down")
		})
		if err == nil || n != want {
			t.Fatalf("%s: %d attempts, want %d", op, n, want)
		}
	}
}

func TestClientAppliesCalleeTimeout(t *testing.T) {
	c := resilience.NewClient("orders", defaults(t), resilience.Policies{"/o.O/Get": {Timeout: 30 * time.Millisecond}})
	err := c.Call(context.Background(), "/o.O/Get", func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})
	if weft.CodeOf(err) != weft.CodeDeadlineExceeded {
		t.Fatalf("err %v", err)
	}
}

func TestClientBreakerOpens(t *testing.T) {
	c := resilience.NewClient("orders", defaults(t))
	calls := 0
	for range 500 {
		_ = c.Call(context.Background(), "/o.O/Create", func(context.Context) error {
			calls++
			return weft.NewError(weft.CodeUnavailable, "", "down")
		})
	}
	if calls > 100 {
		t.Fatalf("breaker let %d of 500 calls through to a failing dependency", calls)
	}
}

func BenchmarkServer(b *testing.B) {
	cfg := defaults(b)
	mw := resilience.Server(cfg, resilience.Shedder(shed.New(cfg.Shedding, shed.CPU(func() float64 { return 0 }))),
		resilience.Methods(resilience.Policies{"/s.S/M": {RateLimit: 1e9, MaxConcurrency: 1000}}))
	h := mw(func(context.Context, any) (any, error) { return nil, nil })
	ctx := ctxFor("/s.S/M")
	b.ReportAllocs()
	for b.Loop() {
		_, _ = h(ctx, nil)
	}
}
