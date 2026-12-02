#!/usr/bin/env bash
# Run the framework benchmarks. Compare two runs with benchstat:
#   scripts/bench.sh > old.txt; (make a change); scripts/bench.sh > new.txt
#   go run golang.org/x/perf/cmd/benchstat@latest old.txt new.txt
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off
for m in . protohttp transport/grpc; do
  (cd "$m" && go test -run='^$' -bench=. -benchmem -count="${COUNT:-6}" ./...)
done
