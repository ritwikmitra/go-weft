#!/usr/bin/env bash
# Fail when this checkout is slower than BASE (a git ref, default origin/main)
# by more than the gate allows (internal/benchgate): sec/op +15%, B/op +10%,
# or any extra allocation, each only when benchstat finds it significant.
#
#   scripts/bench-gate.sh [BASE]
#   ROUNDS=6 TIME_PCT=15 BYTES_PCT=10 BENCH=. scripts/bench-gate.sh main
#
# BASE is checked out into a temporary worktree and both sides' test
# binaries are built once. They then run in alternating rounds (one run of
# each benchmark per round), so a slow stretch of a shared CI machine hits
# both sides alike. Benchmarks on one side only are reported, not gated.
# The report goes to stdout and, in GitHub Actions, the step summary.
set -euo pipefail
cd "$(dirname "$0")/.."
here=$(pwd)
base=${1:-origin/main}
benchstat=golang.org/x/perf/cmd/benchstat@v0.0.0-20261117185222-4febdb082b2c

work=$(mktemp -d)
trap 'git -C "$here" worktree remove --force "$work/src" >/dev/null 2>&1 || true; rm -rf "$work"' EXIT
git worktree add --quiet --detach "$work/src" "$base"

# build ROOT OUT: compile the test binary of every package with tests in
# the benchmarked modules under ROOT into OUT, and list "dir binary" pairs
# in OUT/list. Modules missing under ROOT are skipped.
build() {
  local root=$1 out=$2
  mkdir -p "$out"
  : > "$out/list"
  grep -v '^#' scripts/bench-modules.txt | while read -r m; do
    [ -f "$root/$m/go.mod" ] || continue
    (cd "$root/$m" && go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.Dir}}{{end}}' ./...)
  done | while read -r dir; do
    bin="$out/$(echo "${dir#"$root"/}" | tr / _).test"
    (cd "$dir" && go test -c -o "$bin" .)
    echo "$dir $bin" >> "$out/list"
  done
}

# run LIST: one run of every benchmark, each binary in its package directory.
run() {
  while read -r dir bin; do
    (cd "$dir" && "$bin" -test.run='^$' -test.bench="${BENCH:-.}" -test.benchmem -test.count=1)
  done < "$1"
}

build "$work/src" "$work/base-bin"
build "$here" "$work/head-bin"
rounds=${ROUNDS:-6}
for i in $(seq "$rounds"); do
  echo "round $i of $rounds" >&2
  run "$work/base-bin/list" >> "$work/base.txt"
  run "$work/head-bin/list" >> "$work/head.txt"
done

(cd "$work" && go run "$benchstat" base.txt head.txt) | tee "$work/report.txt"
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  { echo '```'; cat "$work/report.txt"; echo '```'; } >> "$GITHUB_STEP_SUMMARY"
fi
(cd "$work" && go run "$benchstat" -format csv base.txt head.txt 2>/dev/null) > "$work/report.csv"
go run ./internal/benchgate -time "${TIME_PCT:-15}" -bytes "${BYTES_PCT:-10}" < "$work/report.csv"
