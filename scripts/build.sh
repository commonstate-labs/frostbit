#!/usr/bin/env bash
                                                                                      
                                              
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

COMMIT="$(git rev-parse --short HEAD 2>/dev/null || true)"
TIME="$(git show -s --format=%cI HEAD 2>/dev/null || true)"
COMMIT="${COMMIT:-unknown}"
TIME="${TIME:-unknown}"
TAG="${1:-dev}"
VERSION="${2:-$(git describe --tags --exact-match 2>/dev/null || true)}"
VERSION="${VERSION:-${TAG}}"

LDFLAGS="-X main.BuildCommit=${COMMIT} -X main.BuildTime=${TIME} -X main.BuildTag=${TAG}"
NODE_LDFLAGS="${LDFLAGS} -X main.BuildVersion=${VERSION}"

mkdir -p bin

echo "==> building node version=${VERSION} commit=${COMMIT} time=${TIME} tag=${TAG}"
go build -trimpath -buildvcs=false -ldflags "${NODE_LDFLAGS}" -o bin/node ./cmd/main

echo "==> building explorer"
go build -trimpath -buildvcs=false -ldflags "${LDFLAGS}" -o bin/explorer ./cmd/explorer

echo "==> building node-key"
go build -trimpath -buildvcs=false -o bin/node-key ./cmd/node-key

echo "==> building pq-wallet"
go build -trimpath -buildvcs=false -o bin/pq-wallet ./cmd/pq-wallet

echo "==> done: bin/node bin/explorer bin/node-key bin/pq-wallet"
