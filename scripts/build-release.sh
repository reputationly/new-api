#!/usr/bin/env bash
# 本地出包：前端 + Linux amd64 单二进制。
# 用法：scripts/build-release.sh v0.13.2-ovaijisuan-20261213-abcdef12 [输出目录]
# 版本号必须走完整 import path：-X common.Version 在 Go 1.26 下不会生效。
set -euo pipefail

TAG="${1:?usage: scripts/build-release.sh <tag> [out-dir]}"
OUT_DIR="${2:-dist}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

printf '%s' "$TAG" > VERSION
trap 'git checkout -- VERSION 2>/dev/null || true' EXIT

echo "==> frontend classic ($TAG)"
(cd web/classic && VITE_REACT_APP_VERSION="$TAG" bun run build)

echo "==> frontend mobile ($TAG)"
(cd web/mobile && VITE_REACT_APP_VERSION="$TAG" bun run build)

echo "==> go build linux/amd64"
mkdir -p "$OUT_DIR"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
  go build -trimpath \
  -ldflags "-X github.com/QuantumNous/new-api/common.Version=$TAG" \
  -o "$OUT_DIR/new-api-$TAG" .

echo "==> done: $OUT_DIR/new-api-$TAG"
