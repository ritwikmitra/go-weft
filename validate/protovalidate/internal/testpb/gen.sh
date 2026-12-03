#!/usr/bin/env bash
# Regenerates user.pb.go and user_validate.pb.go (weft's checks), using the buf pinned by the greeter example and
# protoc-gen-go at the version below. buf.lock pins buf/validate.
set -euo pipefail
cd "$(dirname "$0")"
here=$(pwd)
root=$(cd ../../../.. && pwd)
bin=$(mktemp -d)
trap 'rm -rf "$bin"' EXIT
GOBIN=$bin GOWORK=off go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
(cd "$root/cmd/protoc-gen-weft-http" && go build -o "$bin/protoc-gen-weft-http" .)
cat > "$bin/buf.gen.yaml" <<YAML
version: v2
plugins:
  - local: $bin/protoc-gen-go
    out: .
    opt: paths=source_relative
  - local: $bin/protoc-gen-weft-http
    out: .
    opt: paths=source_relative
YAML
buf() { (cd "$root/examples/greeter" && GOWORK=off go tool -modfile=tools/buf.mod buf "$@"); }
[ -f buf.lock ] || buf dep update "$here"
buf generate "$here" --template "$bin/buf.gen.yaml" -o "$here"
