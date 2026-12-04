# 16. Service mesh and the cluster platform

[← 15. Local development and testing](15-local-dev-and-testing.md) · [Tutorial index](../tutorial.md) · Next: [17. Deployment →](17-deployment.md)

**Package:** `weft/mesh` (config only; read by `weft gen`, not at run time). **Commands:** `weft platform install | status`, `weft gen`.

In Kubernetes, weft services run inside a service mesh. The split of responsibilities is deliberate:

| The mesh owns | The application owns |
|---|---|
| Mutual TLS and workload identity | Timeouts, retries, circuit breakers (chapter 7) |
| Service discovery and L7 load balancing | Authentication of end users and authorization (chapter 11) |
| Who may call whom (`mesh.callers`) | Validation (chapter 5) |
| Traffic shifting for canaries (chapter 17) | |
| Ingress (Gateway API) | |

Mesh retries are **turned off** by `weft platform install`, so a failing request is never retried twice (once by the mesh, once by the client) and only idempotent methods are retried.

## 16.1 Prerequisites

- A Kubernetes cluster and `kubectl` pointing at it (`kubectl config current-context`). For a local cluster: [kind](https://kind.sigs.k8s.io/) (`kind create cluster`).
- [helm](https://helm.sh/) 3.
- Cluster-admin rights (the install adds CRDs and cluster-wide components).

A missing tool is WEFT1701; no reachable cluster is WEFT1702.

## 16.2 Install the platform

Once per cluster:

```sh
weft platform install --dry-run          # print the kubectl/helm commands without running them
weft platform install                    # Istio ambient (the default)
weft platform install --mesh linkerd
weft platform install --mesh cilium      # Cilium must be the CNI: use a cluster created without one
weft platform install --with keda,rollouts,argocd   # add-ons for deploy features (chapter 17)
weft platform status                     # what is installed and ready (also: weft mcp's platform_status)
```

The install is safe to repeat. What it installs:

| Component | Version | Notes |
|---|---|---|
| Gateway API CRDs | v1.6.3 (`--gateway-api-version`) | always |
| **Istio ambient** (default) | 1.32.1 (`--istio-version`): base, istiod, CNI, ztunnel | `meshConfig.defaultHttpRetryPolicy.attempts: 0`; shared ingress Gateway `istio-ingress/weft-gateway` |
| **Linkerd** (`--mesh linkerd`) | edge-26.11.3 (Apache-2.0; stable builds need a licence above 50 employees) | Generated trust anchor (kept on re-install); cert-manager 1.21 signs and renews the issuer daily; Envoy Gateway v1.10.0 as the meshed ingress; Linkerd does not retry by default |
| **Cilium** (`--mesh cilium`) | 1.20.5 | CNI with kube-proxy replacement, WireGuard encryption, Cilium's Gateway API. ⚠️ identities are service accounts, not mTLS certificates (Cilium mutual auth is beta) |
| KEDA (`--with keda`) | 2.21.1 | queue-lag autoscaling |
| Argo Rollouts (`--with rollouts`) | 1.10 (chart 2.43.12) + Gateway API plugin v0.18.0 | canaries |
| Argo CD (`--with argocd`) | chart 10.20.4 | GitOps |

| `weft platform` flag | Default | Meaning |
|---|---|---|
| `--mesh` | `istio-ambient` | `istio-ambient`, `linkerd` or `cilium`; must match `mesh.provider` in each service |
| `--context` | current context | kubeconfig context |
| `--with` | none | `keda`, `rollouts`, `argocd` |
| `--gateway-service-type` | `LoadBalancer` | Service type of the ingress gateway: `LoadBalancer`, `NodePort` or `ClusterIP` (use `NodePort` on kind) |
| `--dry-run` | `false` | Print the commands only |
| `--timeout` | `5m` | How long each step may wait for readiness |
| `--istio-version`, `--gateway-api-version` | `1.32.1`, `v1.6.3` | Override pinned versions |

A failing step is WEFT1703; a provider-specific setup problem is WEFT2201.

## 16.3 Configure the service's mesh

In `service.yaml`:

```yaml
mesh:
  provider: istio-ambient            # match weft platform install --mesh
  namespace: shop                    # default: app.name
  callers: [web, billing.finance]    # only these may call: name (same namespace) or name.namespace
  waypoint: auto                     # Istio only: auto | always | never
  gateway:
    hosts: [api.example.com]         # expose HTTP publicly through the shared gateway
    paths: [/v1/orders]
```

Then:

```sh
weft gen                              # writes deploy/gen/mesh/
kubectl apply -k deploy/gen/mesh      # or deploy everything with weft deploy (chapter 17)
```

The values are checked at startup and by `weft gen` (WEFT1704), not when the manifests are applied.

### What `weft gen` writes in `deploy/gen/mesh/`

| Resource | Istio ambient | Linkerd | Cilium |
|---|---|---|---|
| Namespace | ambient mode label | proxy injection, inbound policy `deny` | plain (Cilium covers every pod) |
| ServiceAccount (the workload identity) | yes | yes | yes |
| Service (HTTP, gRPC, MCP ports) | yes | yes | yes |
| Peer authentication | `PeerAuthentication STRICT` (no plaintext) | mTLS by default | WireGuard between nodes |
| Caller policy | `AuthorizationPolicy` for `callers` (+ gateway) | `Server` per port + `AuthorizationPolicy` + `MeshTLSAuthentication` | `CiliumNetworkPolicy` by service account |
| Waypoint | when the service serves gRPC (`waypoint: auto`) | — (sidecars do L7) | — (per-node Envoy) |
| `HTTPRoute` to the gateway | with `gateway.hosts` | with `gateway.hosts` | with `gateway.hosts` |

### Least privilege: `callers`

Only services listed in `mesh.callers` may call this one; **everyone else is denied, also when the list is empty**. A caller is named by its service account: `web` (same namespace) or `billing.finance` (service `billing` in namespace `finance`). The **called** service owns the list, so no caller can grant itself access. Kubelet probes and the gateway (for `gateway.hosts`) are always allowed. Denied callers get `RBAC: access denied` on Istio, 403 on Linkerd, and dropped connections (timeouts) on Cilium.

### Why waypoints (Istio)

gRPC keeps long-lived HTTP/2 connections; ztunnel balances **connections**, so one client would stick to one pod. With `waypoint: auto`, a service that serves gRPC goes through its namespace's waypoint, which balances **each request**. `always` forces the waypoint (needed for HTTP canary traffic splitting east-west), `never` skips it. Linkerd's sidecars and Cilium's Envoy balance per request already.

### Exposing the service: `gateway`

`gateway.hosts` routes those host names (and `gateway.paths` prefixes, default `/`) to the service's HTTP port through the shared ingress gateway. Without hosts the service stays internal. The admin port is never exposed.

## 16.4 Calling services inside the mesh

Use plain-text gRPC to the Kubernetes DNS name; the mesh adds mTLS:

```go
conn, err := wgrpc.NewClient("dns:///payments.payments.svc.cluster.local:9090",
	tel.GRPCClient(), wgrpc.Resilience(paymentsClient))
```

and make sure the callee lists you in its `mesh.callers`.

## Configuration reference

### `mesh` (package `mesh`)

| Key | Default | Meaning |
|---|---|---|
| `mesh.provider` | `istio-ambient` | `istio-ambient`, `linkerd` or `cilium` |
| `mesh.namespace` | `""` | Kubernetes namespace; empty means `app.name` |
| `mesh.trust_domain` | `cluster.local` | Mesh trust domain, used in caller identities |
| `mesh.waypoint` | `auto` | Istio only: `auto` (when the service serves gRPC), `always`, `never` |
| `mesh.callers` | `[]` | Services allowed to call, as `name` or `name.namespace`; everyone else is denied |
| `mesh.gateway.hosts` | `[]` | Public host names routed to the service; empty keeps it internal |
| `mesh.gateway.paths` | `[/]` | Path prefixes routed for those hosts |

---

[← 15. Local development and testing](15-local-dev-and-testing.md) · [Tutorial index](../tutorial.md) · Next: [17. Deployment →](17-deployment.md)
