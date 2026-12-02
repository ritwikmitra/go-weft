#!/usr/bin/env bash
# Fail if the stripped hello example binary exceeds the size budget.
# Without telemetry the example was 14.0 MB; the OpenTelemetry SDK and OTLP
# exporters (milestone 2) add ~4.4 MB, almost all of it the SDK itself.
# weft's own share (vs bare grpc-go + net/http + health + reflection) was
# ~1.4 MB when the budget was set; the doc's target is <= 3 MB.
set -euo pipefail
cd "$(dirname "$0")/../examples/hello"
export GOWORK=off
budget=${SIZE_BUDGET_BYTES:-20971520} # 20 MiB
out=$(mktemp -d)/hello
go build -trimpath -ldflags='-s -w' -o "$out" ./cmd/hello
size=$(wc -c < "$out" | tr -d ' ')
echo "hello (stripped): $size bytes, budget $budget bytes"
if [ "$size" -gt "$budget" ]; then
  echo "FAIL: binary exceeds size budget" >&2
  exit 1
fi
