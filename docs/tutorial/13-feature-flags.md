# 13. Feature flags

[← 12. Background jobs and workflows](12-jobs.md) · [Tutorial index](../tutorial.md) · Next: [14. MCP: tools for AI agents →](14-mcp.md)

**Package:** `weft/flags/openfeature` (separate module; manual wiring).

weft evaluates flags through [OpenFeature](https://openfeature.dev/), the vendor-neutral flag API, so the flag service (flagd, LaunchDarkly, Unleash, GO Feature Flag, ConfigCat, ...) is a **provider** you choose, not code you rewrite.

## 13.1 Wire it

```sh
go get github.com/ritwikmitra/go-weft/flags/openfeature
go get github.com/open-feature/go-sdk-contrib/providers/flagd   # or your vendor's provider
```

```go
import (
	of "github.com/open-feature/go-sdk/openfeature"
	flagd "github.com/open-feature/go-sdk-contrib/providers/flagd/pkg"
	weftflags "github.com/ritwikmitra/go-weft/flags/openfeature"
)

// internal/conf: Flags weftflags.Config `yaml:"flags"`

provider, err := flagd.NewProvider()     // reads FLAGD_HOST, FLAGD_PORT, ...
if err != nil {
	return err
}
flags, err := weftflags.New(ctx, provider, cfg.Flags)   // waits until the provider is ready (WEFT2601 after init_timeout)
if err != nil {
	return err
}
mw = append(mw, flags.Middleware())                      // after authn.Middleware
app := weft.New(cfg.App, weft.Servers(tel, adminSrv, flags, grpcSrv, httpSrv))   // Stop shuts the provider down
```

The service refuses to start if the provider is not ready within `flags.init_timeout`: a service running without its flags would silently serve every default value.

## 13.2 Evaluate flags

Pass the request `ctx`:

```go
func (s *OrdersService) CreateOrder(ctx context.Context, req *ordersv1.CreateOrderRequest) (*ordersv1.Order, error) {
	newPricing, _ := s.deps.Flags.Client().BooleanValue(ctx, "new-pricing", false, of.EvaluationContext{})
	if newPricing {
		// ...
	}
}
```

The middleware puts into each request's evaluation context:

| Attribute | Value |
|---|---|
| targeting key | the verified caller's subject (`authn`) |
| every claim of the caller's credential | e.g. `tenant`, `email`, `roles` |
| `operation` (`weftflags.AttributeOperation`) | `/orders.v1.OrdersService/CreateOrder` |

So targeting rules ("10% of users", "tenant = acme", "only on CreateOrder") work without handlers passing anything. Anything you put into the `of.EvaluationContext{}` argument is merged in.

`flags.Client()` is the OpenFeature client for all flag types (`BooleanValue`, `StringValue`, `IntValue`, `FloatValue`, `ObjectValue`, and the `...ValueDetails` variants).

## 13.3 Tests

Use OpenFeature's in-memory provider:

```go
import "github.com/open-feature/go-sdk/openfeature/memprovider"

provider := memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
	"new-pricing": {State: memprovider.Enabled, DefaultVariant: "on",
		Variants: map[string]any{"on": true, "off": false}},
})
flags, err := weftflags.New(ctx, provider, config.Defaults[weftflags.Config]())
```

## Configuration reference

### `flags` (package `flags/openfeature`; the section name is yours)

| Key | Default | Meaning |
|---|---|---|
| `flags.domain` | `""` | OpenFeature domain the provider is bound to; empty binds it as the default provider |
| `flags.init_timeout` | `10s` | Time allowed for the provider to become ready at startup |

Related error code: WEFT2601 (feature flag provider not ready).

---

[← 12. Background jobs and workflows](12-jobs.md) · [Tutorial index](../tutorial.md) · Next: [14. MCP: tools for AI agents →](14-mcp.md)
