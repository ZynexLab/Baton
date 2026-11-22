#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT="$ROOT/backend/bin"
mkdir -p "$OUT"

echo "==> 1. Building unified React frontend into embedded webui..."
(cd "$ROOT/web" && npm run build:embed)

echo "==> 2. Building Go binaries..."
cd "$ROOT/backend"
for target in \
  "darwin/arm64/baton-hub" \
  "darwin/arm64/baton-runner" \
  "windows/amd64/baton-hub" \
  "windows/amd64/baton-runner" \
  "linux/amd64/baton-hub" \
  "linux/amd64/baton-relay" \
  "linux/arm64/baton-hub"; do
  IFS=/ read -r os arch bin <<< "$target"
  ext=""
  [ "$os" = "windows" ] && ext=".exe"
  echo "    Building ${bin}-${os}-${arch}${ext} ..."
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags="-s -w" \
    -o "$OUT/${bin}-${os}-${arch}${ext}" "./cmd/${bin}"
done

echo "==> Done! Binaries written to $OUT"
