#!/usr/bin/env bash
# Release every weft module at the same version, e.g.:
#   scripts/release.sh v0.2.0
#
# Sub-modules depend on the root module, so the release takes two commits:
#   1. sub-modules require root@VERSION; tag the root module VERSION
#   2. tidy sub-modules against the published root (go.sum); tag each
#      sub-module <dir>/VERSION
# Afterwards `go install github.com/ritwikmitra/go-weft/cmd/weft@VERSION`
# works and `weft new` scaffolds services that depend on VERSION.
set -euo pipefail
cd "$(dirname "$0")/.."

version=${1:?usage: scripts/release.sh vX.Y.Z}
[[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || { echo "bad version $version" >&2; exit 1; }
root=github.com/ritwikmitra/go-weft
dependents=(protohttp transport/grpc otel pubsub/nats pubsub/kafka data/postgres cache/otter cache/redis cache/natskv transport/connect codec/sonic codec/vtproto log/zap log/zerolog cache/rueidis cache/bloom data/mysql authz/casbin authz/openfga authz/opa jobs/river jobs/asynq jobs/temporal validate/protovalidate authn/jwt otel/prometheus pubsub/cloudevents resilience/redisrate flags/openfeature mcp cmd/weft)
submodules=(protohttp transport/grpc otel pubsub/nats pubsub/kafka data/postgres cache/otter cache/redis cache/natskv transport/connect codec/sonic codec/vtproto log/zap log/zerolog cache/rueidis cache/bloom data/mysql authz/casbin authz/openfga authz/opa jobs/river jobs/asynq jobs/temporal validate/protovalidate authn/jwt otel/prometheus pubsub/cloudevents resilience/redisrate flags/openfeature testing/containers mcp cmd/protoc-gen-weft-http cmd/weft)

[ -z "$(git status --porcelain)" ] || { echo "working tree not clean" >&2; exit 1; }
[ "$(git rev-parse --abbrev-ref HEAD)" = main ] || { echo "not on main" >&2; exit 1; }
git fetch -q origin main
[ "$(git rev-parse HEAD)" = "$(git rev-parse origin/main)" ] || { echo "main is not in sync with origin" >&2; exit 1; }
git rev-parse -q --verify "refs/tags/$version" >/dev/null && { echo "tag $version exists" >&2; exit 1; }

echo "==> step 1: sub-modules require $root@$version"
for m in "${dependents[@]}"; do (cd "$m" && go mod edit -require="$root@$version"); done
git add -A
git diff --cached --quiet || git commit -q -m "Prepare $version"
git tag -a "$version" -m "weft $version"
git push -q origin main "$version"

echo "==> step 2: tidy sub-modules against the published root"
export GOWORK=off GOFLAGS=-mod=mod
for m in "${dependents[@]}"; do
  ok=
  for i in 1 2 3 4 5 6; do
    if (cd "$m" && go mod tidy && go build ./...); then ok=1; break; fi
    echo "   waiting for $root@$version to reach the module proxy ($i)..."; sleep 10
  done
  [ -n "$ok" ] || { echo "cannot tidy $m against $root@$version" >&2; exit 1; }
done
git add -A
git diff --cached --quiet || git commit -q -m "Release $version"
tags=()
for m in "${submodules[@]}"; do
  git tag -a "$m/$version" -m "weft $m $version"
  tags+=("$m/$version")
done
git push -q origin main "${tags[@]}"

echo "==> warm the module proxy"
for m in "" "${submodules[@]/#//}"; do
  GOPROXY=https://proxy.golang.org go list -m "$root$m@$version" >/dev/null || true
done
echo "Released $version. Install with:"
echo "  go install $root/cmd/weft@$version"
