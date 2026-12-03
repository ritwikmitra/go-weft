package openfeature

import (
	"context"
	"net/http"
	"testing"
	"time"

	of "github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"

	"github.com/ritwikmitra/go-weft/authn"
	"github.com/ritwikmitra/go-weft/transport"
)

type call struct{ op string }

func (c call) Kind() transport.Kind            { return transport.KindHTTP }
func (c call) Operation() string               { return c.op }
func (c call) RequestHeader() transport.Header { return http.Header{} }
func (c call) ReplyHeader() transport.Header   { return http.Header{} }

// betaForAlice is on only for the targeting key "alice" and only on the
// operation "/o.v1.Orders/Checkout".
func betaForAlice() memprovider.InMemoryFlag {
	eval := func(this memprovider.InMemoryFlag, flat of.FlattenedContext) (any, of.ProviderResolutionDetail) {
		on := flat[of.TargetingKey] == "alice" && flat[AttributeOperation] == "/o.v1.Orders/Checkout" && flat["tier"] == "gold"
		return on, of.ProviderResolutionDetail{Reason: of.TargetingMatchReason}
	}
	return memprovider.InMemoryFlag{
		Key: "beta", State: memprovider.Enabled, DefaultVariant: "off",
		Variants:         map[string]any{"on": true, "off": false},
		ContextEvaluator: &eval,
	}
}

func newFlags(t *testing.T) *Flags {
	provider := memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{"beta": betaForAlice()})
	f, err := New(context.Background(), provider, Config{Domain: t.Name(), InitTimeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// evaluate runs the middleware for a request by subject to op and
// returns the value of "beta" inside the handler.
func evaluate(t *testing.T, f *Flags, op, subject string) bool {
	ctx := transport.NewServerContext(context.Background(), call{op: op})
	if subject != "" {
		ctx = authn.NewContext(ctx, authn.Principal{Subject: subject, Claims: map[string]any{"tier": "gold"}})
	}
	got, err := f.Middleware()(func(ctx context.Context, _ any) (any, error) {
		return f.Client().BooleanValue(ctx, "beta", false, of.EvaluationContext{})
	})(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	return got.(bool)
}

func TestTargetsVerifiedCaller(t *testing.T) {
	f := newFlags(t)
	if !evaluate(t, f, "/o.v1.Orders/Checkout", "alice") {
		t.Error("alice on Checkout: flag off, want on")
	}
	if evaluate(t, f, "/o.v1.Orders/Checkout", "bob") {
		t.Error("bob: flag on, want off")
	}
	if evaluate(t, f, "/o.v1.Orders/Get", "alice") {
		t.Error("alice on Get: flag on, want off")
	}
	if evaluate(t, f, "/o.v1.Orders/Checkout", "") {
		t.Error("anonymous: flag on, want off")
	}
}

func TestStopIsIdempotent(t *testing.T) {
	f := newFlags(t)
	done := make(chan error, 1)
	go func() { done <- f.Start(context.Background()) }()
	for range 2 {
		if err := f.Stop(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
