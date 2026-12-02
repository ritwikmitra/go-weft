#!/usr/bin/env bash
# Format, vet and test every module (race detector on). Used by CI.
set -euo pipefail
cd "$(dirname "$0")/.."
status=0
while read -r m; do
  echo "==> $m"
  (
    cd "$m"
    unformatted=$(gofmt -l . | grep -v '^gen/' || true)
    if [ -n "$unformatted" ]; then echo "gofmt needed:"; echo "$unformatted"; exit 1; fi
    case "$m" in examples/*) GOWORK=off go mod tidy -diff ;; esac  # examples build standalone in CI
    go vet ./...
    go test -race -count=1 ./...
  ) || status=1
done < scripts/modules.txt
exit $status
