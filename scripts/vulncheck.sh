#!/usr/bin/env bash
# Run govulncheck in every module (scripts/modules.txt). It fails when code
# calls a function with a known vulnerability, in a dependency or in the
# standard library of the Go running it, so run it with the newest Go.
set -euo pipefail
cd "$(dirname "$0")/.."
govulncheck=golang.org/x/vuln/cmd/govulncheck@v1.10.0
go version
status=0
while read -r m; do
  echo "== $m"
  (cd "$m" && go run "$govulncheck" ./...) || status=1
done < scripts/modules.txt
exit "$status"
