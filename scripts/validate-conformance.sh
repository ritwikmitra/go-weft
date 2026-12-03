#!/usr/bin/env bash
# Runs protovalidate's conformance suite against weft's validation: the
# checks protoc-gen-weft-http generates, with protovalidate for the
# messages they do not cover, as validate.Middleware runs them. Violation
# messages must match protovalidate's exactly. It also fails if fewer
# cases than expected reached the generated checks, so a regression
# cannot quietly hand them all to protovalidate.
set -euo pipefail
cd "$(dirname "$0")/.."
version=v1.2.0          # protovalidate release; also in validate/conformance/gen.sh
min_generated=1500      # cases answered by generated checks (1536 at v1.2.0)
bin=$(mktemp -d)
trap 'rm -rf "$bin"' EXIT
GOBIN=$bin GOWORK=off go install github.com/bufbuild/protovalidate/tools/protovalidate-conformance@$version
validate/conformance/gen.sh
(cd validate/conformance && GOWORK=off go build -o "$bin/executor" ./executor)
WEFT_CONFORMANCE_STATS=$bin/stats "$bin/protovalidate-conformance" --strict_message "$bin/executor"
read -r generated engine < <(awk '{g+=$1; e+=$2} END {print g, e}' "$bin/stats")
echo "generated checks answered $generated cases, protovalidate $engine"
[ "$generated" -ge "$min_generated" ] || { echo "only $generated cases reached the generated checks (want >= $min_generated)" >&2; exit 1; }
