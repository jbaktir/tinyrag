#!/usr/bin/env bash
# Build the Go binaries: local CLI and server, Lambda arm64 bootstrap + zip,
# and the linux amd64 server binary for the Cloud Run image.
set -euo pipefail
cd "$(dirname "$0")/.."
ROOT="$(pwd)"
if [ -d "$HOME/.local/go/bin" ]; then
  export PATH="$HOME/.local/go/bin:$PATH"
fi
mkdir -p dist
LDFLAGS="-s -w"

echo "== build =="
CGO_ENABLED=0 go build -C go -trimpath -ldflags "$LDFLAGS" -o "$ROOT/dist/tinyrag" ./cmd/tinyrag
CGO_ENABLED=0 go build -C go -trimpath -ldflags "$LDFLAGS" -o "$ROOT/dist/bootstrap-local" ./cmd/bootstrap
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -C go -trimpath -ldflags "$LDFLAGS" -o "$ROOT/dist/bootstrap-linux-amd64" ./cmd/bootstrap
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -C go -trimpath -ldflags "$LDFLAGS" -o "$ROOT/dist/bootstrap" ./cmd/bootstrap

echo "== fixture index for the lambda zip =="
BUILD_STORE="${TMPDIR:-/tmp}/tinyrag-build-store.json"
rm -f "$BUILD_STORE"
"$ROOT/dist/tinyrag" ingest corpus --store "$BUILD_STORE" >/dev/null
"$ROOT/dist/tinyrag" build --store "$BUILD_STORE" --index "$ROOT/dist/graph.idx" >/dev/null

# The zip holds bootstrap at the root and the index at data/graph.idx, which is
# the default TINYRAG_INDEX path (Lambda cwd is /var/task).
echo "== lambda zip =="
rm -rf dist/package
mkdir -p dist/package/data
cp dist/bootstrap dist/package/bootstrap
cp dist/graph.idx dist/package/data/graph.idx
(cd dist/package && rm -f ../function.zip && zip -q -X -r ../function.zip bootstrap data && unzip -l ../function.zip | tail -4)

echo "== sizes =="
ls -l dist/tinyrag dist/bootstrap-local dist/bootstrap-linux-amd64 dist/bootstrap dist/graph.idx dist/function.zip | awk '{printf "%-32s %10d bytes\n", $9, $5}'
