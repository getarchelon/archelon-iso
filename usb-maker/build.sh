#!/bin/sh
# Build Archelon USB Maker for every OS into usb-maker/dist/.
# Needs Go 1.22+, or Docker (then it builds in the golang image).
set -eu
cd "$(dirname "$0")"
version=${VERSION:-$(date -u +%Y.%m.%d)}
if ! command -v go >/dev/null 2>&1; then
  exec docker run --rm -u "$(id -u):$(id -g)" -e HOME=/tmp -e VERSION="$version" \
    -v "$PWD:/src" -w /src golang:1.23 ./build.sh
fi
rm -rf dist && mkdir dist
for target in windows/amd64:windows-x64.exe darwin/arm64:macos-apple-silicon darwin/amd64:macos-intel \
              linux/amd64:linux-x64 linux/arm64:linux-arm64; do
  platform=${target%%:*} suffix=${target#*:}
  CGO_ENABLED=0 GOOS=${platform%/*} GOARCH=${platform#*/} go build -trimpath \
    -ldflags "-s -w -X main.version=$version" -o "dist/archelon-usb-maker-$suffix" .
done
ls -la dist
