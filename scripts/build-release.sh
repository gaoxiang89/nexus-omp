#!/bin/sh
# Build all release artifacts into dist/ (run `npm run build` first for the JS bundle).
set -eu
cd "$(dirname "$0")/.."
mkdir -p dist

for target in windows/amd64 windows/arm64 linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
  goos="${target%/*}"
  goarch="${target#*/}"
  ext=""
  if [ "$goos" = "windows" ]; then
    ext=".exe"
  fi
  out="dist/nexus-omp-${goos}-${goarch}${ext}"
  echo "building ${out}"
  CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" go build -trimpath -ldflags="-s -w" -o "$out" .
done

if [ -f dist/nexus-omp.mjs ]; then
  (cd dist && sha256sum nexus-omp-windows-amd64.exe nexus-omp-windows-arm64.exe \
    nexus-omp-linux-amd64 nexus-omp-linux-arm64 \
    nexus-omp-darwin-amd64 nexus-omp-darwin-arm64 nexus-omp.mjs > SHA256SUMS)
fi
ls -lh dist
