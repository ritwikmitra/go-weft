# 17. Deployment

[← 16. Service mesh and the cluster platform](16-mesh-and-platform.md) · [Tutorial index](../tutorial.md) · Next: [18. Reference →](18-reference.md)

**Package:** `weft/deploy` (config only; read by `weft gen`). **Commands:** `weft gen`, `weft deploy plan | apply | release`, `weft pgo pull`, `weft platform install --with keda,rollouts,argocd`.

You describe the workload in `service.yaml` under `deploy:`; `weft gen` writes Kubernetes manifests; `weft deploy` builds the image with [ko](https://ko.build/) and applies the manifests in two reviewed steps. There is no Dockerfile and no hand-written YAML.

## 17.1 From config to manifests

```yaml
deploy:
  replicas: 2                  # also the autoscaler minimum
  max_replicas: 10
  resources: {cpu: 250m, memory: 256Mi, memory_limit: 512Mi}
  secret_env: [orders-secrets] # every key becomes an env var, e.g. WEFT_POSTGRES_URL
```

```sh
weft gen
```

`deploy/gen/` then contains:

| Path | Contents |
|---|---|
| `deploy/gen/kustomization.yaml` | Includes `mesh` and `app` |
| `deploy/gen/mesh/` | Namespace, ServiceAccount, Service, mesh policies, waypoint, HTTPRoute (chapter 16) |
| `deploy/gen/app/workload.yaml` | A Deployment (`rolling`) or an Argo Rollout with its AnalysisTemplate and routes (`canary`) |
| `deploy/gen/app/scaling.yaml` | An HPA on CPU, or a KEDA ScaledObject when `queues` is set (no autoscaler when `max_replicas == replicas`) |
| `deploy/gen/app/pdb.yaml` | A PodDisruptionBudget |
| `deploy/gen/app/kustomization.yaml` | The resources above plus `service.yaml` as a ConfigMap with a content hash in its name, so **a config change rolls the pods** |
| `deploy/gen/alerts/` | Burn-rate alerts as a PrometheusRule (`deploy.alerts`) |
| `deploy/gen/argocd/application.yaml` | An Argo CD Application, only when `deploy.gitops.repo` is set |

`weft check` reports drift (WEFT1301); a bad `deploy:` value fails `weft gen` (WEFT1706).

What the generated workload does for you:

- **Probes on the admin port**: startup and liveness on `/livez`, readiness on `/readyz` (which passes only after warm-up, chapter 4).
- **Graceful shutdown**: `WEFT_APP_DRAIN_DELAY=5s` and `terminationGracePeriodSeconds` = `app.stop_timeout + app.drain_delay + 5s`.
- **Security**: non-root, read-only root filesystem, no privilege escalation, all capabilities dropped.
- **Telemetry identity**: `OTEL_RESOURCE_ATTRIBUTES` with the pod name and revision, used by the canary analysis.
- **Memory**: `resources.memory_limit` becomes the container limit, and `app.memory_limit_ratio` (90%) of it the Go memory limit.
- **CPU**: requests only by default (`cpu_limit: ""`), avoiding CFS throttling; Go sizes `GOMAXPROCS` to a CPU limit if you set one.

## 17.2 Images with ko

`.ko.yaml` builds a static binary onto `gcr.io/distroless/static-debian12:nonroot`, for `linux/amd64` and `linux/arm64`, with `-trimpath` and stripped symbols. Builds are reproducible, so an unchanged service gets the same digest. A `cmd/<service>/default.pgo` is used automatically (17.9). You do not run ko yourself; `weft deploy` does.

Choose where images go: `--repo` or `KO_DOCKER_REPO` (for example `ghcr.io/you`). For a kind cluster use `kind.local`, which loads the image into the cluster directly.

## 17.3 Secrets

`service.yaml` becomes a ConfigMap, so never put credentials in it. Create Secrets with External Secrets, Sealed Secrets or kubectl, using `WEFT_*` names as keys:

```sh
kubectl -n orders create secret generic orders-secrets \
  --from-literal=WEFT_POSTGRES_URL='postgres://orders:...@db:5432/orders' \
  --from-literal=WEFT_REDIS_URL='rediss://...'
```

and list them under `deploy.secret_env`.

## 17.4 Plan, review, apply

```sh
weft platform install --with keda,rollouts      # once per cluster, if you use queues or canaries
weft deploy plan --repo ghcr.io/you             # build + push, kubectl diff, save the plan
weft deploy apply --approve 3f9c2a...           # apply exactly that plan
```

`plan`:

1. builds and pushes the image with ko,
2. resolves `deploy/gen` with the image digest,
3. runs `kubectl diff` against the cluster and prints it (the very first plan lists every object as new),
4. saves the resolved manifests under a **digest** in your user cache directory, and prints the digest.

`apply --approve <digest>` applies exactly those manifests, and only:

- **once** (a second apply of the same plan is refused),
- **within an hour** of planning,
- to the **same kubeconfig context** it was planned against.

Otherwise it fails with WEFT1708. Agents can call `deploy_plan` through `weft mcp`, but there is no apply tool: a person reviews the diff and approves the digest. Use `--json` for machine-readable output and `--context` to pick a context. Build, push or apply failures are WEFT1707.

## 17.5 Autoscaling

**CPU (default):** an HPA between `replicas` and `max_replicas`, aiming at `cpu_target`% of the CPU request. Set `max_replicas` equal to `replicas` to turn autoscaling off. The HPA needs metrics-server (managed clusters have it; kind does not).

**Queue lag (KEDA):** for consumers (chapter 9), list subjects or topics:

```yaml
deploy:
  queues:
    orders.created: {lag: 100}               # aim for ~100 pending messages per replica
    orders.paid:    {group: billing, lag: 50}
  nats_monitoring: nats.nats.svc:8222        # where KEDA reads NATS consumer lag
```

`weft gen` writes a KEDA ScaledObject with the CPU trigger plus a `nats-jetstream` or `kafka` lag trigger per queue; the consumer name comes from `pubsub.ConsumerName(group, subject)`, matching what weft's NATS driver creates. Needs `weft platform install --with keda`.

**Disruption budget:** a PodDisruptionBudget keeps replicas available during node drains.

## 17.6 Canary releases with Argo Rollouts

```yaml
deploy:
  rollout:
    strategy: canary
    steps: [10, 50]                 # % of traffic; 100% follows the last step
    pause: 2m                       # time at each step
    prometheus: http://prometheus.monitoring:9090
    success_rate: 0.99
    max_latency: 300ms
```

Needs `weft platform install --with rollouts` and a way to split traffic: a waypoint (Istio; `mesh.waypoint: always` for HTTP-only services), Linkerd's sidecars, Cilium's Envoy (HTTP only), or `mesh.gateway.hosts`. Argo Rollouts' Gateway API plugin shifts weights on the east-west HTTPRoute/GRPCRoute and on the gateway route.

**How the canary is judged.** An AnalysisTemplate queries the RED metrics of the **canary's own pods** (selected by pod-template hash) and compares them with stable's. A check fails when the canary:

- breaks `success_rate` (share of requests that are not server faults) **and** has more server faults than stable by more than `max_error_increase`, or
- breaks `max_latency` at `latency_percentile` **and** is slower than stable by more than `max_latency_ratio`.

Comparing with stable means a fix released while stable is failing can still go through. Checks start `initial_delay` after the canary gets traffic, run every `analysis.interval` over the last `analysis.window`, skip windows with fewer than `analysis.min_requests` canary requests, and roll back after `failure_limit + 1` failed checks. A bad release is rolled back roughly `initial_delay + window + failure_limit × interval` after it gets traffic (about 2 minutes with the defaults).

```sh
kubectl argo rollouts get rollout orders -n orders --watch   # follow a rollout (kubectl plugin)
```

Telemetry must reach that Prometheus (chapter 6), and `initial_delay` should be at least `telemetry.metric_interval`.

## 17.7 Burn-rate alerts

On by default, from the same SLOs as the canary (`success_rate`, and `latency_percentile` within `max_latency`): a PrometheusRule with Google SRE workbook multiwindow, multi-burn-rate alerts. They **page** when the error budget of `alerts.period` burns fast (2% in 1 h, 5% in 6 h) and open a **ticket** when it burns steadily (10% in a day or in three days). `weft deploy` applies them only where the PrometheusRule CRD (Prometheus Operator) exists. Set `alerts.runbook_url` to link your runbook.

## 17.8 GitOps with Argo CD

For production, deploy from Git instead of a laptop:

```yaml
deploy:
  gitops:
    repo: https://github.com/you/orders
    path: deploy/release       # default
    revision: main             # default
```

- `weft gen` writes `deploy/gen/argocd/application.yaml`, an Argo CD Application syncing `deploy/release`.
- `weft deploy release` builds and pushes the image and writes `deploy/release/kustomization.yaml`: `deploy/gen` with the image pinned **by digest**.
- The generated CI (`.github/workflows/weft.yml`) runs `weft check`, `govulncheck` and `buf breaking` on pull requests, and on `main` runs `weft deploy release` (to `ghcr.io`), signs the image with cosign (keyless) and opens a pull request with the new `deploy/release`. Merging it is the deploy; Argo CD syncs it.

So what runs in production is always a reviewed commit. Install Argo CD with `weft platform install --with argocd`.

## 17.9 Profile-guided optimisation

```sh
kubectl -n orders port-forward deploy/orders 9091 &
weft pgo pull --from http://localhost:9091 --seconds 60
git add cmd/orders/default.pgo && git commit -m "Refresh PGO profile"
```

Records a CPU profile from each `--from` admin URL (repeat the flag to merge several instances), merges them into `cmd/<service>/default.pgo`; `go build` and ko then optimise for that workload (usually 2–14% less CPU). Profile under real traffic and refresh it now and then. `--cmd` picks the main package when `./cmd` has several. A failed recording is WEFT1709.

## 17.10 A complete first deploy on kind

```sh
kind create cluster
weft platform install --gateway-service-type NodePort --with rollouts
cd orders
weft gen
weft deploy plan --repo kind.local
weft deploy apply --approve <digest printed above>
kubectl -n orders get pods
kubectl -n orders port-forward svc/orders 8080 &
curl localhost:8080/v1/hello/Ada
```

## Configuration reference

### `deploy` (package `deploy`)

| Key | Default | Meaning |
|---|---|---|
| `deploy.replicas` | `2` | Replicas, and the autoscaler's minimum |
| `deploy.max_replicas` | `10` | Autoscaler maximum; equal to `replicas` turns autoscaling off |
| `deploy.cpu_target` | `70` | Average CPU use (% of the request) the autoscaler aims for |
| `deploy.resources.cpu` | `100m` | CPU request |
| `deploy.resources.memory` | `128Mi` | Memory request |
| `deploy.resources.cpu_limit` | `""` | CPU limit; empty (recommended) avoids CFS throttling |
| `deploy.resources.memory_limit` | `256Mi` | Memory limit; `app.memory_limit_ratio` of it becomes the Go memory limit |
| `deploy.secret_env` | `[]` | Secrets whose keys become environment variables |
| `deploy.queues.<subject>.group` | `""` | Consumer group; empty = `app.name` |
| `deploy.queues.<subject>.lag` | `100` | Pending messages per replica KEDA aims for |
| `deploy.nats_monitoring` | `nats.nats.svc:8222` | NATS monitoring endpoint for KEDA |
| `deploy.rollout.strategy` | `rolling` | `rolling` (Deployment) or `canary` (Argo Rollout) |
| `deploy.rollout.steps` | `[10, 50]` | Canary traffic percentages, ascending |
| `deploy.rollout.pause` | `2m` | Time at each canary step |
| `deploy.rollout.prometheus` | `http://prometheus.monitoring:9090` | Prometheus the analysis queries |
| `deploy.rollout.success_rate` | `0.99` | Share of canary requests that must not be server faults |
| `deploy.rollout.max_error_increase` | `0.005` | How far the canary's fault share may exceed stable's before a `success_rate` breach fails it |
| `deploy.rollout.latency_percentile` | `0.95` | Latency percentile compared (p99 needs ~10× the requests) |
| `deploy.rollout.max_latency` | `500ms` | Canary latency above which it may fail |
| `deploy.rollout.max_latency_ratio` | `1.2` | How many times stable's latency the canary's may reach before a `max_latency` breach fails it |
| `deploy.rollout.analysis.interval` | `30s` | Time between checks (at most `pause`) |
| `deploy.rollout.analysis.window` | `1m` | Traffic each check looks back over (at least `interval`) |
| `deploy.rollout.analysis.failure_limit` | `1` | Failed checks tolerated; one more rolls back |
| `deploy.rollout.analysis.min_requests` | `100` | Canary requests a window needs to be judged |
| `deploy.rollout.analysis.initial_delay` | `30s` | Delay before the first check (at least `telemetry.metric_interval`) |
| `deploy.alerts.enabled` | `true` | Generate the burn-rate PrometheusRule |
| `deploy.alerts.period` | `720h` | SLO period (at least `72h`) |
| `deploy.alerts.runbook_url` | `""` | Runbook linked from each alert |
| `deploy.gitops.repo` | `""` | Git repository Argo CD syncs; empty = no Application |
| `deploy.gitops.path` | `deploy/release` | Directory Argo CD syncs |
| `deploy.gitops.revision` | `main` | Branch, tag or commit to sync |

### `weft deploy` flags

| Command | Flag | Default | Meaning |
|---|---|---|---|
| `weft deploy *` | `--context` | current context | kubeconfig context |
| `plan`, `release` | `--repo` | `$KO_DOCKER_REPO` | Image repository (`kind.local` for kind) |
| `apply` | `--approve` | (required) | Digest printed by `plan` |

Related error codes: WEFT1706 (invalid deploy config), WEFT1707 (deploy step failed), WEFT1708 (plan not applicable), WEFT1709 (profile not recorded).

---

[← 16. Service mesh and the cluster platform](16-mesh-and-platform.md) · [Tutorial index](../tutorial.md) · Next: [18. Reference →](18-reference.md)
