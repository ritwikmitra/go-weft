# Milestone 10: security review

Reviewed 2026-12-03 at commit `1167c97` plus the benchstat gate and `Cache.Warm`. The review covered the framework, the code `weft new` and `weft gen` write, the CLI (including `weft mcp`, which agents drive) and the CI of both weft and generated services. Each finding is fixed in this milestone unless its status says otherwise.

## 1. Scope and trust boundaries

| Boundary | Who is on the other side | What protects it |
|---|---|---|
| Public HTTP (through the ingress gateway) | Anyone | Gateway, `authn` (JWT), validation, rate limits, body and header limits |
| Mesh: HTTP, gRPC and MCP ports | Workloads named in `mesh.callers` | mTLS identities (Istio, Linkerd) or service-account labels (Cilium), deny by default |
| Admin port (health, pprof, `/metrics`, `/openapi.json`) | Kubelet probes; people with `kubectl port-forward` | No mesh rule admits it on any provider |
| Shared infrastructure (Postgres, Redis, NATS, Kafka) | Every service holding the credentials | Credentials from Kubernetes secrets (`deploy.secret_env`) |
| `weft mcp` (stdio) | A coding agent, and whatever text the agent has read | Fixed tool set, audit log, no apply tool |
| `weft dev` containers | This machine | Loopback-only ports (this milestone) |
| CI | Pull requests, third-party actions | `contents: read` by default, pinned actions (this milestone) |

## 2. Automated scans

- **govulncheck v1.10.0, every module (36).** With the local Go 1.27.1, every module that uses `net/http` was affected by up to seven standard-library vulnerabilities (GO-2026-6859, -6617, -6613, -6612, -6611, -6608, -6603; `otel` also GO-2026-6809 in `crypto/x509` and GO-2026-6610). With Go 1.27.4, all 36 modules report no vulnerabilities, so none of the dependencies has a reachable known vulnerability. Building with an old point release is therefore the risk (finding 2). `scripts/vulncheck.sh` now runs in CI with the newest Go, and generated services run govulncheck in their own CI.
- **gosec (through golangci-lint), every module.** It reported 55 findings, all triaged as false positives:
  - G304, G301, G306 (38): the CLI reads and writes the user's own repository (source files written 0644 on purpose). Files that matter (audit log, deploy plans, profiles, the Linkerd anchor certificate) are already 0600 in 0700 directories.
  - G115 (12): duration and timestamp conversions in the cache's entry encoding and similar code.
  - G404 (3): `math/rand` for cache TTL jitter and XFetch, not secrets.
  - G204 (3): subprocesses (go, kubectl, helm) run with an argument vector, never a shell.
  - G202 (1): the MySQL outbox's `IN (?,?,…)` builds placeholders; the values are parameters.
  - G104, G703 (2): one unchecked error in test-output parsing, and a test.

## 3. Findings

| # | Severity | Area | Finding | Status |
|---|---|---|---|---|
| 1 | High | `weft mcp` | Tool arguments could become flags. The `test` and `bench` tools put `packages` straight into `go test`, so `packages: "-exec=/path/prog"` ran any program; `scaffold`'s name, `explain`'s code and `config`'s mode were positional values that could start with `-`. `dir` could point anywhere on disk. An agent following instructions planted in a file it read could thus run code outside the tools the audit log describes | **Fixed**: package patterns may not start with `-`; positional values follow `--`; flag values use `--flag=value`; `config` accepts only its three modes; every tool's `dir` must resolve (symlinks included) inside the directory `weft mcp` runs in (`cmd/weft/mcpguard.go`) |
| 2 | High | Generated CI | `setup-go` read `go-version-file: go.mod`, which installs exactly the `go` directive's version (1.26.7). Release images were built with a Go missing the fixes in §2 | **Fixed**: `go-version: stable`, plus a govulncheck step in the check job |
| 3 | Medium | `authn/jwt` | A token without `exp` was accepted. It stays valid until the issuer stops publishing its signing key, often for months | **Fixed**: `exp` is required; `auth.allow_no_expiry` opts out. The zero value is the safe one, so `NewFromKeys` with a hand-built Config is safe too |
| 4 | Medium | `authn/jwt` | Discovery and the key set could be fetched over plain HTTP. Anyone on the path could substitute keys, after which any token they sign is accepted | **Fixed**: `issuer`, `jwks_url` and the discovered `jwks_uri` must be https, except on loopback (local issuers and tests) |
| 5 | Medium | `weft dev` | Containers published ports on every interface: Postgres and MySQL with their well-known passwords, Valkey and NATS without one, Grafana, and Toxiproxy's API (which can open a proxy to anywhere the container reaches). They were reachable from any network the laptop joined | **Fixed**: every port is published on 127.0.0.1. Dependencies and Toxiproxy share a `weft-dev` network, so proxies reach dependencies by container name instead of through `host.docker.internal` (which would not reach loopback-only ports on Linux). Verified: the ports refuse connections on the LAN address, and a 300 ms latency fault still applies |
| 6 | Medium | Config | `--print-config effective` printed credentials, such as the password in `WEFT_POSTGRES_URL`. So did `weft config` and the `config` MCP tool, which places them in an agent's context and transcript | **Fixed**: `secret:"true"` marks credentials (Postgres, MySQL, Redis, rueidis, asynq and NATS URLs; the OpenFGA token). They print redacted (only the password in URLs and DSNs). `--print-config effective-secrets` keeps them for `weft dev`, which rewrites the URLs for Toxiproxy; the MCP tool does not offer it |
| 7 | Medium | Deploy | Pods mounted a Kubernetes API token they never use. Code execution in a pod would get a cluster credential | **Fixed**: `automountServiceAccountToken: false` on the workload. Verified on kind with each mesh (Istio ambient 1.32.1, Linkerd 2026.11.3, Cilium 1.20.5), using a service from `weft new` and `weft deploy`. The app container mounts only its config, and the pod becomes ready. A caller in `mesh.callers` gets 200. A caller outside it gets 403 (Istio's waypoint, Linkerd) or has its connection dropped (Cilium). Linkerd's proxy still gets its mTLS identity from the projected token it mounts itself (`/var/run/secrets/tokens`) |
| 8 | Medium | `weft/mcp` | (a) Tool calls reached the middleware without the HTTP request's headers, so `authn.Middleware` refused every call (fail closed) and authentication was unusable for MCP. (b) Sessions never expired, so abandoned sessions grew memory without bound. (c) There was no cross-origin check, so a web page in a browser that can reach the port could call tools. (d) There was no read or idle timeout | **Fixed**: headers are passed through (tested with a bearer token); `mcp.session_timeout` (default 10m); `http.CrossOriginProtection` refuses cross-site browser requests (tested); read 30s, idle 2m (no write timeout, because event streams stay open). Bodies were already capped by the SDK |
| 9 | Low | CI (weft and generated) | Actions were pinned by mutable tags (`@v5`), and golangci-lint was installed `@latest`. A re-pointed tag runs in jobs holding `id-token: write` and `packages: write` | **Fixed**: actions are pinned to commit SHAs with the version in a comment; golangci-lint is pinned to v2.15.0; Dependabot updates the pins (`.github/dependabot.yml` for weft and generated services, which also get Go module updates) |
| 10 | Low | gRPC | Request metadata was bounded only by grpc-go's 16 MiB default | **Fixed**: `grpc.max_header_list` (default 1 MiB, like net/http's header limit) |
| 11 | Low | `authz` docs | The package examples used `authz.HeaderSubject("x-user-id")`. Any caller that does not come through the gateway (every mesh caller) can set that header | **Fixed**: the examples use `authn.Subject`; `HeaderSubject`'s doc says when it is safe |
| 12 | Low | Errors | `wgrpc` clients turn a callee's status into a `*weft.Error`. A handler that returns it passes on the callee's code, reason and metadata, for example a callee's `PERMISSION_DENIED` becomes the caller's | **Documented**: a rule in the generated `AGENTS.md` (map callee errors to this service's own). Changing the default would change retry and breaker behaviour across services; revisit with a `weft.Remote` marker if services get this wrong |
| 13 | Low | `resilience/redisrate` | `BySubject` does not limit anonymous requests, and `ByHeader` does not limit requests without the header or with rotating values | **Documented** (already, in each function's doc). Pair them with the per-replica limiter, or key on a header the gateway overwrites |
| 14 | Info | Supply chain | §4.13 of the preferences lists SLSA provenance. Releases have ko's SBOM and a cosign signature, but no provenance attestation | **Open**: add `actions/attest-build-provenance` to the generated release job once it can be tested against a real registry |
| 15 | Info | Admin port | pprof is on by default, and `/debug/pprof/cmdline` shows `--set` values. No mesh rule admits the admin port, so only kubelet probes and port-forwards reach it | **Accepted**: pass credentials through the environment, never `--set` |
| 16 | Info | gRPC | No per-connection `MaxConcurrentStreams`. Through a waypoint or sidecar, many clients share one connection, so a low cap would throttle them all | **Accepted**: load shedding (`resilience`) bounds concurrent work per replica |
| 17 | Info | Cache | Anyone with the L2 (Redis) credentials can write entries the service decodes and serves | **Accepted**: L2 is inside the trust boundary; give each service its own Redis ACL user and key prefix (`caches.<name>`) |

## 4. Controls checked and found sound

- **Errors and logs.** Errors that are not `weft.Error` reach clients as a generic INTERNAL, with the cause kept for logs. Panics are recovered and logged with the stack; the client sees INTERNAL. Request logs carry the operation, code and duration, never headers or bodies. Authentication failures show a generic UNAUTHENTICATED; the reason is in the log only.
- **HTTP.**
  - Timeouts: `read_header_timeout` 5s, read and write 30s.
  - Request bodies are capped by `max_body` (4 MiB) through `MaxBytesReader`.
  - Header size is bounded by net/http's 1 MiB default.
  - h2c is accepted only because the mesh provides mTLS.
- **gRPC.** Message size limits of 4 MiB; keepalive with grpc-go's ping enforcement.
- **authn/jwt.**
  - Algorithms: never `none`. The algorithm comes from the key, so an RSA key cannot verify an HMAC token.
  - Claims: `aud` is required. In discovery, the document must name the configured issuer.
  - Key refresh: a refresh for an unknown `kid` is rate-limited (`min_refresh_interval`), and discovery reads are capped at 1 MiB.
  - Verified-token cache: entries are keyed by SHA-256, so the cache holds no tokens. An entry never outlives `exp`, and only verified tokens enter the cache, so failed tokens cannot fill it.
- **authz.** It fails closed: an authorizer error is UNAVAILABLE, never allow.
- **Mesh.** Deny by default on all three providers:
  - Istio: an ALLOW policy limited to the service's ports, with PeerAuthentication STRICT.
  - Linkerd: `default-inbound-policy: deny`, plus a Server per port.
  - Cilium: a CiliumNetworkPolicy.
- **Pods.** They run non-root with seccomp RuntimeDefault, a read-only root filesystem, every capability dropped and no privilege escalation, on a distroless non-root image.
- **Deploying.** `weft deploy apply` applies only a plan whose digest a person approved, to the same context, once. Plans and the audit log are 0600 in 0700 directories.
- **Linkerd identity.** The trust anchor's private key goes to the cluster over kubectl's stdin, and `--dry-run` prints a placeholder; only the public certificate is written to disk.
- **Validation and data.** Patterns use RE2, which runs in linear time, so there is no ReDoS. SQL is parameterised throughout (sqlc, pgx, database/sql).

## 5. Follow-ups

- Provenance attestation in generated releases (finding 14).
- A `weft.Remote` marker so `ToStatus` and `WriteError` can map callee errors automatically (finding 12).
