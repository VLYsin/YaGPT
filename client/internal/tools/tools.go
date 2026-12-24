//go:build tools

// Package tools pins build-time helpers used by scripts/build-airplay.sh.
package tools

import (
    _ "github.com/ebitengine/purego"
    _ "github.com/skrashevich/station-airplay/cmd/station-pcm-package"
)
