#!/usr/bin/env bash
# Run the framework benchmarks (the modules in scripts/bench-modules.txt):
# the middleware chain, routing, resilience (breaker, shedding), the cache
# hit path, telemetry, codecs and validation.
#
#   COUNT  runs of each benchmark (default 6; benchstat wants at least 6)
#   BENCH  -bench pattern (default .)
#
# scripts/bench-gate.sh compares this checkout with another and fails on a
# regression. By hand:
#   scripts/bench.sh > old.txt; (make a change); scripts/bench.sh > new.txt
#   go run golang.org/x/perf/cmd/benchstat@latest old.txt new.txt
set -euo pipefail
cd "$(dirname "$0")/.."
grep -v '^#' scripts/bench-modules.txt | while read -r m; do
  (cd "$m" && go test -run='^$' -bench="${BENCH:-.}" -benchmem -count="${COUNT:-6}" ./...)
done
