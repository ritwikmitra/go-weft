#!/usr/bin/env bash
# Checks that `weft gen` touches go.mod and go.sum only when the
# protovalidate engine must be added or removed: a fresh service is
# regenerated unchanged, gains the engine for a timestamp rule, keeps the same
# bytes when regenerated, and returns to its original go.mod and go.sum
# when the rule goes. Run on each supported Go version (CI does).
set -euo pipefail
cd "$(dirname "$0")/.."
root=$(pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
go build -o "$work/weft" ./cmd/weft
(cd "$work" && ./weft new shop --module example.com/shop --weft-replace "$root" >/dev/null)
cd "$work/shop"
proto=api/shop/v1/shop.proto
snapshot() { cat go.mod go.sum | shasum | cut -d' ' -f1; }
gen() { "$work/weft" gen >/dev/null; }

base=$(snapshot)
gen
[ "$(snapshot)" = "$base" ] || { echo "regenerating a fresh service changed go.mod or go.sum" >&2; exit 1; }

cp "$proto" "$work/plain.proto"
sed -i.bak -e 's#^import "google/api/annotations.proto";#import "google/api/annotations.proto";\nimport "google/protobuf/timestamp.proto";#' \
  -e 's#^message SayHelloRequest {#message SayHelloRequest {\n  google.protobuf.Timestamp born = 2 [(buf.validate.field).timestamp.lt_now = true];#' "$proto"
gen
grep -q 'go-weft/validate/protovalidate ' go.mod || { echo "a timestamp rule did not add the engine" >&2; exit 1; }
with=$(snapshot)
gen
[ "$(snapshot)" = "$with" ] || { echo "regenerating with the engine changed go.mod or go.sum" >&2; exit 1; }

cp "$work/plain.proto" "$proto"
gen
[ "$(snapshot)" = "$base" ] || { echo "removing the rule did not restore go.mod and go.sum" >&2; exit 1; }
echo "weft gen: go.mod and go.sum change only when the engine is added or removed ($(go version | cut -d' ' -f3))"
