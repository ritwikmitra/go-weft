package catalog

// adapterEntries are the codes of the optional adapters: authorization,
// jobs, the transports, stores and meshes added in milestone 8, and
// validation, authentication, distributed rate limits and feature flags.
var adapterEntries = map[string]Entry{
	"WEFT2001": {
		Title: "Request not authorized",
		Cause: "authz.Middleware asked the Authorizer (casbin, OpenFGA, OPA or your own) and it did not allow the request. A request without a subject fails with UNAUTHENTICATED, one with a subject with PERMISSION_DENIED.",
		Fix:   "Check the caller's identity (the Subject func, for example the header the gateway sets from the JWT) and the policy for that operation. A public operation must be allowed for the empty subject.",
	},
	"WEFT2002": {
		Title: "Authorization check failed",
		Cause: "The Authorizer could not decide: the policy store was unreachable (OpenFGA), evaluation failed (OPA, casbin), or it timed out. The request is refused with UNAVAILABLE (fail closed).",
		Fix:   "Check the authorizer's backend and the error in the log. Embedded authorizers (casbin, OPA) only fail on a broken policy or input; OpenFGA fails when its server is down.",
	},
	"WEFT2003": {
		Title: "Invalid authorizer setup",
		Cause: "An authorizer could not be built: the casbin model or policy did not load, the Rego policy did not compile or its query is empty, or the OpenFGA store or model ID is missing.",
		Fix:   "Fix the policy named in the error. For OPA, `opa check` reports compile errors; for casbin, check the model's request definition matches the request the adapter sends.",
	},
	"WEFT2101": {
		Title: "Job runner failed",
		Cause: "A job adapter (River, asynq or Temporal) could not connect to its backend, start its workers, or stop within the App's stop timeout.",
		Fix:   "Check the backend (Postgres for River, Redis for asynq, the Temporal frontend) and the jobs config section. Registered workers must cover every queue or task queue configured.",
	},
	"WEFT2201": {
		Title: "Invalid mesh provider setup",
		Cause: "mesh.provider names a mesh whose prerequisites are missing: Linkerd needs its trust anchor and issuer certificates, Cilium must be the cluster's CNI (a cluster created without its default CNI).",
		Fix:   "Run `weft platform install --mesh <provider>` on a cluster that meets the listed prerequisite, or set mesh.provider back to istio-ambient.",
	},
	"WEFT2301": {
		Title: "Request breaks its validation rules",
		Cause: "validate.Middleware checked the request against the buf.validate rules in its proto (with the checks `weft gen` generates, or protovalidate for rules beyond them) and at least one failed. The request is refused with INVALID_ARGUMENT before the handler runs; the error's metadata maps each field path (or (message) for a message rule) to what is wrong.",
		Fix:   "Callers: fix the fields named in the error's metadata. Service owners: the rules are in the request message's buf.validate options in the .proto; change them there and run weft gen.",
	},
	"WEFT2302": {
		Title: "Validation rules could not be evaluated",
		Cause: "protovalidate could not compile or run a rule of the request message: a CEL expression with a type error, or a rule that does not fit its field. Every request of that type fails with INTERNAL until the rule is fixed.",
		Fix:   "Fix the rule named in the logged error, in the .proto's buf.validate options. `buf lint` with the PROTOVALIDATE rule reports most such rules before they ship.",
	},
	"WEFT2303": {
		Title: "Validation engine out of step",
		Cause: "A request type uses buf.validate rules the generated checks do not cover (custom CEL, rules on well-known types such as timestamps, predefined rules), so it needs weft/validate/protovalidate, and either go.mod does not match what gen/ imports or validate_engine=off forbids it. Also reported when go.mod still requires the engine after no request needs it.",
		Fix:   "Run `weft gen`: it adds or removes weft/validate/protovalidate in go.mod to match the generated code. With validate_engine=off, change the rule named in the error to one the generated checks cover, or allow the engine.",
	},
	"WEFT2401": {
		Title: "Request not authenticated",
		Cause: "authn.Middleware found no credential (no Authorization: Bearer header) on an operation that is not Public, or the Verifier refused it: bad signature, expired, not yet valid, another issuer or audience, or no subject. The client sees a generic message; the log has the reason.",
		Fix:   "Send a current token from the configured issuer for this API's audience (auth.audience). For an operation that must be reachable without one, list it in authn.Public. Check the log line's error for the exact reason.",
	},
	"WEFT2402": {
		Title: "Credential could not be verified",
		Cause: "The Verifier could not check a credential for a reason other than the credential itself, for example the issuer's key set could not be fetched. The request fails with UNAVAILABLE so clients retry.",
		Fix:   "Check that the issuer's discovery document and key set (jwks_uri) are reachable from the service and the error in the log.",
	},
	"WEFT2403": {
		Title: "Invalid authentication setup",
		Cause: "The JWT verifier could not be built: auth.issuer and auth.jwks_url are both empty, auth.audience is empty, discovery failed or names a different issuer, or the key set could not be fetched at startup.",
		Fix:   "Set auth.issuer to the identity provider's issuer URL exactly as its tokens carry it in iss, and auth.audience to this API's identifier. The provider must be reachable when the service starts.",
	},
	"WEFT2501": {
		Title: "Rate limit exceeded",
		Cause: "redisrate.Limiter counted more requests for this key (subject, API key, tenant) than rate per period allows across all replicas. The request is refused with RESOURCE_EXHAUSTED and a Retry-After header.",
		Fix:   "Callers: wait for Retry-After (also retry_after_ms in the metadata) before retrying. Service owners: raise rate, period or burst in the rate limit config if the limit is too tight.",
	},
	"WEFT2502": {
		Title: "Rate limit could not be checked",
		Cause: "The Redis call that counts the request failed or exceeded rate_limit.timeout, and fail_open is false, so the request is refused with UNAVAILABLE.",
		Fix:   "Check that Redis is reachable and fast; set fail_open: true to let requests through while it is not, if the limit is a quota rather than a protection.",
	},
	"WEFT2601": {
		Title: "Feature flag provider not ready",
		Cause: "openfeature.New waited flags.init_timeout for the OpenFeature provider (flagd, LaunchDarkly, ...) to become ready, and it did not, or it reported an error.",
		Fix:   "Check the provider's connection settings and that its service is reachable; raise flags.init_timeout for a provider that loads slowly.",
	},
}
