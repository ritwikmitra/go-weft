#!/usr/bin/env bash
# Generates Go code, with weft's validation checks, for protovalidate's
# conformance cases into gen/ (not committed). Run by
# scripts/validate-conformance.sh; the protovalidate version below must
# match the harness version there.
set -euo pipefail
cd "$(dirname "$0")"
here=$(pwd)
root=$(cd ../.. && pwd)
version=v1.2.0
protos=$(GOWORK=off GOFLAGS=-mod=mod go list -m -f '{{.Dir}}' github.com/bufbuild/protovalidate@$version)/proto
work=$(mktemp -d)
trap 'chmod -R u+w "$work"; rm -rf "$work"' EXIT
cp -R "$protos/protovalidate" "$protos/protovalidate-testing" "$work/"
chmod -R u+w "$work"
rm -rf "$work/protovalidate-testing/tests"   # migration tests, not conformance cases
GOBIN="$work/bin" GOWORK=off go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
(cd "$root/cmd/protoc-gen-weft-http" && go build -o "$work/bin/protoc-gen-weft-http" .)
cat > "$work/buf.yaml" <<YAML
version: v2
modules:
  - path: protovalidate
  - path: protovalidate-testing
YAML
cat > "$work/buf.gen.yaml" <<YAML
version: v2
managed:
  enabled: true
  override:
    - file_option: go_package_prefix
      value: github.com/ritwikmitra/go-weft/validate/conformance/gen
    - file_option: go_package
      path: buf/validate/validate.proto
      value: buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate
plugins:
  - local: $work/bin/protoc-gen-go
    out: $here/gen
    opt: paths=source_relative
  - local: $work/bin/protoc-gen-weft-http
    out: $here/gen
    opt: paths=source_relative
YAML
rm -rf gen
(cd "$root/examples/greeter" && GOWORK=off go tool -modfile=tools/buf.mod buf generate "$work" --template "$work/buf.gen.yaml" --path "$work/protovalidate-testing/buf")
