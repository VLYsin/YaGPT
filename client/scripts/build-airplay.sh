#!/bin/sh
# Build the ARM64 station AirPlay receiver and embed the native PCM output helper.
set -eu
ROOT=$(CDPATH= cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"
PATH="/usr/local/go/bin:$PATH"
export PATH
OUT=${1:-/tmp/yagpt-station-airplay}
VERSION=${VERSION:-dev}
TMPDIR=${TMPDIR:-/tmp}
PACKAGER="$TMPDIR/station-pcm-package"

CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath \
  -ldflags "-s -w -X main.version=$VERSION" -o "$OUT" ./cmd/station-airplay
CGO_ENABLED=0 go build -o "$PACKAGER" github.com/skrashevich/station-airplay/cmd/station-pcm-package
"$PACKAGER" -arch arm64 -binary "$OUT"
echo "built packaged receiver: $OUT"