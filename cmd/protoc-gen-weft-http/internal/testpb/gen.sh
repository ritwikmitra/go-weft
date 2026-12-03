#!/usr/bin/env bash
# Regenerates shop.pb.go (protoc-gen-go only: the plugin's tests run the
# validation generator on its descriptors themselves), using the buf
# pinned by the greeter example.
set -euo pipefail
cd "$(dirname "$0")"
here=$(pwd)
root=$(cd ../../../.. && pwd)
bin=$(mktemp -d)
trap 'rm -rf "$bin"' EXIT
GOBIN=$bin GOWORK=off go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
cat > "$bin/buf.gen.yaml" <<YAML
version: v2
plugins:
  - local: $bin/protoc-gen-go
    out: .
    opt: paths=source_relative
YAML
(cd "$root/examples/greeter" && GOWORK=off go tool -modfile=tools/buf.mod buf generate "$here" --template "$bin/buf.gen.yaml" -o "$here")
