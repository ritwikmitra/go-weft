#!/usr/bin/env bash
# Run golangci-lint in every module.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off
root=$(pwd)
status=0
while read -r m; do
  echo "==> $m"
  (cd "$m" && golangci-lint run --config "$root/.golangci.yml" ./...) || status=1
done < scripts/modules.txt
exit $status
