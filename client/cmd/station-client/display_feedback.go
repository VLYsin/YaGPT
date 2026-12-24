package main

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"time"
)

const stationDisplayBin = "/data/opt/bin/yagpt-station-display"

var displayVolumeGate = make(chan struct{}, 1)

// Best-effort use of the already installed Quasar display helper. Only the
// latest pending volume change runs, and it never replaces the clock or touches
// LEDs when the helper is absent or busy.
func showDisplayVolume(v int) {
	if v < 0 || v > 100 {
		return
	}
	select {
	case displayVolumeGate <- struct{}{}:
	default:
		return
	}
	go func() {
		defer func() { <-displayVolumeGate }()
		st, e := os.Stat(stationDisplayBin)
		if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		_ = exec.CommandContext(ctx, stationDisplayBin, "volume", strconv.Itoa(v)).Run()
	}()
}
