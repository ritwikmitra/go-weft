# 11. Authentication and authorization

[← 10. Caching](10-caching.md) · [Tutorial index](../tutorial.md) · Next: [12. Background jobs and workflows →](12-jobs.md)

**Packages:** `weft/authn` and `weft/authz` (core), `weft/authn/jwt` (jwx v3), `weft/authz/casbin`, `weft/authz/openfga`, `weft/authz/opa` (separate modules). **Scaffold:** `--with auth` (JWT authentication).

Three layers answer three questions:

| Layer | Question | Where |
|---|---|---|
| Service mesh | Which **workload** is calling? (mTLS identities, `mesh.callers`) | chapter 16 |
| `authn` | Which **end user or client** is calling? (verifies a credential) | this chapter |
| `authz` | May **this caller** run **this operation** on **this data**? | this chapter |

## 11.1 Authentication with JWTs (`--with auth`)

```sh
weft new orders --module github.com/you/orders --with auth
```

`service.yaml` gains an `auth:` section; replace both values with your identity provider's (Auth0, Okta, Keycloak, Entra ID, Google, Dex, ...):

```yaml
auth:
  issuer: https://issuer.example.com     # the token's iss; keys come from <issuer>/.well-known/openid-configuration
  audience: [orders]                     # this API's identifier; a token must name at least one
```

`main.go`:

```go
// Fetches the issuer's keys now, so a service that cannot verify tokens
// fails at startup (WEFT2403) instead of refusing every request.
verifier, err := weftjwt.New(ctx, cfg.Auth)
if err != nil {
	return err
}
mw := []weft.Middleware{
	tel.Middleware(),
	middleware.Recovery(logger),
	middleware.Logging(logger),
	resilience.Server(cfg.Resilience, resilience.Methods(ordersv1.OrdersServicePolicies)),
	authn.Middleware(verifier, authn.Public("/grpc.health.v1.Health/Check")),
	validate.Middleware(ordersv1.OrdersServiceValidation),
}
// ...
weft.Servers(tel, adminSrv, verifier, grpcSrv, httpSrv)   // verifier refreshes keys in the background until Stop
```

Calling the service:

```sh
curl -H "Authorization: Bearer $TOKEN" localhost:8080/v1/orders/o-1
grpcurl -plaintext -H "authorization: Bearer $TOKEN" -d '{"id":"o-1"}' localhost:9090 orders.v1.OrdersService/GetOrder
```

### What the verifier checks

- Signature against the issuer's JSON Web Key Set (discovered over **https**; plain http only for loopback addresses), or `jwks_url` if set.
- `iss` equals `issuer`; `aud` contains one of `audience` (required, so a token meant for another API never passes).
- `exp` is required (unless `allow_no_expiry`), and `exp`, `nbf`, `iat` are checked with `leeway` for clock skew.
- The key set is refreshed every `refresh_interval`, and again when a token names an unknown key ID (rotation), at most every `min_refresh_interval`.
- A verified token is remembered (by SHA-256) for `verified_cache_ttl`, never past its `exp`: about 0.2 µs instead of ~50 µs for an ES256 signature check.

### Outcomes

| Request | Result |
|---|---|
| No credential, operation not public | `UNAUTHENTICATED` (WEFT2401) |
| Credential refused (bad signature, expired, wrong audience) | `UNAUTHENTICATED` (WEFT2401); the client sees a generic message, the log has the reason |
| Credential could not be checked (keys unreachable) | `UNAVAILABLE` / `AUTHN_UNAVAILABLE` (WEFT2402), so clients retry |
| Valid | The caller is stored in the context |

### Middleware options

```go
authn.Middleware(verifier,
	authn.Public("/orders.v1.OrdersService/ListProducts", "/grpc.health.v1.Health/Check"),   // no credential needed
	authn.Header("x-api-key", ""),   // read the credential from another header; "" = no scheme prefix
)
```

`Public` operations still verify a credential **if one is sent**, so a handler can tell signed-in callers apart. The default header is `Authorization` with scheme `Bearer`.

### Reading the caller in a handler

```go
p, ok := authn.FromContext(ctx)              // ok is false for anonymous callers on public operations
if !ok {
	return nil, weft.NewError(weft.CodeUnauthenticated, "LOGIN_REQUIRED", "sign in to see your orders")
}
if !p.HasScope("orders.read") {
	return nil, weft.NewError(weft.CodePermissionDenied, "SCOPE_MISSING", "orders.read scope required")
}
tenant, _ := p.Claims["tenant"].(string)     // any claim; treat Claims as read-only
```

`Principal` has `Subject` (the `sub` claim, or `subject_claim`), `Issuer`, `Scopes` (from `scope` as a space-separated string or `scp` as a list, per `scope_claim`), `Expires` and `Claims`. `authn.Subject(ctx)` returns just the subject.

In tests, skip tokens entirely: `ctx := authn.NewContext(context.Background(), authn.Principal{Subject: "alice", Scopes: []string{"orders.read"}})`.

### Fixed keys and other verifiers

- `weftjwt.NewFromKeys(cfg, keys)` verifies against a fixed `jwk.Set` (a shared HMAC secret, keys from a file); nothing is fetched. `cfg.Issuer` and `cfg.Audience` still apply.
- Any type with `Verify(ctx, credential string) (authn.Principal, error)` is an `authn.Verifier` (API keys in a database, mTLS headers, opaque tokens). Wrap `authn.ErrInvalid` for refused credentials; any other error means "could not check" and becomes `UNAVAILABLE`.

### Adding auth by hand

`go get github.com/ritwikmitra/go-weft/authn/jwt`, add `Auth weftjwt.Config \`yaml:"auth"\`` to the config, then the three pieces of `main.go` shown above.

## 11.2 Authorization (`weft/authz`)

`authz.Middleware` asks an `Authorizer` about every request, after authentication:

```go
mw = append(mw,
	authn.Middleware(verifier),
	authz.Middleware(authorizer, authn.Subject),   // the subject authn verified
	validate.Middleware(ordersv1.OrdersServiceValidation),
)
```

The authorizer sees an `authz.Request` with the `Subject` (empty for anonymous requests, which still reach it, so policies can allow public operations), the `Operation` (`/orders.v1.OrdersService/GetOrder`) and the decoded request `Message` (for decisions on fields such as which order or tenant).

| Decision | Result |
|---|---|
| Allowed | The request continues |
| Refused, no subject | `UNAUTHENTICATED` (WEFT2001) |
| Refused, with subject | `PERMISSION_DENIED` (WEFT2001) |
| Authorizer error (cannot decide) | `UNAVAILABLE` / `AUTHZ_UNAVAILABLE` (WEFT2002): it fails **closed** |

Write your own by implementing `Allow(ctx, authz.Request) (bool, error)`, or use an adapter below.

`authz.HeaderSubject("x-user")` reads the subject from a header set by an ingress gateway that verified the token (for example Istio's `outputClaimToHeaders`). Only use it if the gateway always overwrites that header **and** no caller can reach the service without going through the gateway; prefer `authn.Subject`.

### casbin: RBAC, ABAC, ACL (`authz/casbin`)

```sh
go get github.com/ritwikmitra/go-weft/authz/casbin github.com/casbin/casbin/v3
```

```go
import (
	casbinv3 "github.com/casbin/casbin/v3"
	casbinmodel "github.com/casbin/casbin/v3/model"
	weftcasbin "github.com/ritwikmitra/go-weft/authz/casbin"
)

m, err := casbinmodel.NewModelFromString(weftcasbin.RBACModel)
e, err := casbinv3.NewSyncedEnforcer(m, "policy.csv")   // or a database adapter
a, err := weftcasbin.New(e)                             // WEFT2003 if the model's request does not match
mw = append(mw, authz.Middleware(a, authn.Subject))
```

`RBACModel` decides on `(subject, operation)`, with roles and `keyMatch` wildcards. `policy.csv`:

```
p, admin, /orders.v1.OrdersService/*
p, viewer, /orders.v1.OrdersService/GetOrder
g, alice, admin
g, bob, viewer
```

For ABAC, pass other values with `weftcasbin.Request(func(r authz.Request) []any { ... })`, for example a field of `r.Message`; they must match your model's `request_definition`. Use a `SyncedEnforcer` (or `SyncedCachedEnforcer`) if policies change at run time; `a.Unwrap()` returns it.

### OpenFGA: relationship-based access (`authz/openfga`)

```sh
go get github.com/ritwikmitra/go-weft/authz/openfga
```

```go
import "github.com/ritwikmitra/go-weft/authz/openfga"

// internal/conf: OpenFGA openfga.Config `yaml:"openfga"`
a, err := openfga.Connect(cfg.OpenFGA)                 // WEFT2003 without a store ID or with a bad URL
mw = append(mw, authz.Middleware(a, authn.Subject))
```

By default it checks `user:<subject>` has relation `can_call` on `operation:<pkg.Service/Method>`; anonymous requests are checked as `user:*`. For object-level checks (may this user read **this** order?), replace the check:

```go
a.WithCheck(func(r authz.Request) client.ClientCheckRequest {
	req := r.Message.(*ordersv1.GetOrderRequest)
	return client.ClientCheckRequest{User: "user:" + r.Subject, Relation: "viewer", Object: "order:" + req.GetId()}
})
```

Each check gets `openfga.timeout` (retries included) and one SDK retry on overload. `a.Unwrap()` returns the OpenFGA client for writing tuples and models. Pin `model_id` in production so a model change is a deploy.

### OPA / Rego, in process (`authz/opa`)

```sh
go get github.com/ritwikmitra/go-weft/authz/opa
```

```go
import (
	"github.com/open-policy-agent/opa/v1/rego"
	"github.com/ritwikmitra/go-weft/authz/opa"
)

//go:embed authz.rego
var policy string

a, err := opa.New(ctx, "data.weft.authz.allow", rego.Module("authz.rego", policy))   // compile errors: WEFT2003
mw = append(mw, authz.Middleware(a, authn.Subject))
```

```rego
package weft.authz

default allow := false
allow if input.subject == "admin"
allow if startswith(input.operation, "/orders.v1.OrdersService/Get")
```

The policy sees `input.subject` and `input.operation`; add request fields with `a.WithInput(func(r authz.Request) any { ... })`. Any `rego` option works (`rego.Load` for files or bundles, `rego.Store` for data). Evaluation is in process, about 5 µs per decision, no sidecar.

## Configuration reference

### `auth` (package `authn/jwt`)

| Key | Default | Meaning |
|---|---|---|
| `auth.issuer` | `""` | Expected `iss`; unless `jwks_url` is set, keys are discovered from `<issuer>/.well-known/openid-configuration` |
| `auth.jwks_url` | `""` | JSON Web Key Set URL, instead of discovery |
| `auth.audience` | `[]` | Accepted `aud` values; **required** |
| `auth.leeway` | `30s` | Clock skew tolerated for `exp`, `nbf`, `iat` |
| `auth.allow_no_expiry` | `false` | Accept tokens without `exp` |
| `auth.subject_claim` | `sub` | Claim identifying the caller |
| `auth.scope_claim` | `scope` | Claim with the scopes: space-separated string (`scope`) or list (`scp`) |
| `auth.refresh_interval` | `15m` | Background key-set refresh interval |
| `auth.min_refresh_interval` | `1m` | Least time between refreshes caused by unknown key IDs |
| `auth.fetch_timeout` | `5s` | Timeout of each discovery or key-set request |
| `auth.verified_cache_size` | `10000` | Verified tokens remembered; `0` turns the cache off |
| `auth.verified_cache_ttl` | `1m` | How long a verified token is accepted from the cache (never past `exp`) |

### `openfga` (package `authz/openfga`)

| Key | Default | Meaning |
|---|---|---|
| `openfga.url` | `http://localhost:8080` | OpenFGA HTTP API URL |
| `openfga.store_id` | `""` | Store to check against; **required** |
| `openfga.model_id` | `""` | Authorization model; empty uses the latest (pin it in production) |
| `openfga.api_token` | `""` | Pre-shared key (secret; prefer `WEFT_OPENFGA_API_TOKEN`) |
| `openfga.timeout` | `250ms` | Time for one check, retries included |

casbin and OPA take no `service.yaml` section; their models and policies are files or code.

Related error codes: WEFT2001–2003 (authorization), WEFT2401–2403 (authentication).

---

[← 10. Caching](10-caching.md) · [Tutorial index](../tutorial.md) · Next: [12. Background jobs and workflows →](12-jobs.md)
