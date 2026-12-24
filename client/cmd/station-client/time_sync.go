package main

import (
	"os/exec"
	"strconv"
	"time"
)

// clockOffset returns true when the station wall clock differs enough from the
// authenticated Core heartbeat to safely step it. The station has no battery
// RTC; after boot it can stay in 1970 for tens of seconds before chrony.
func clockSyncNeeded(server time.Time, now time.Time) (int64, bool) {
	if server.IsZero() || server.Year() < 2024 || server.Year() > 2100 || now.Year() < 2024 {
		if server.IsZero() {
			return 0, false
		}
		return server.Unix(), true
	}
	diff := server.Sub(now)
	if diff > 2*time.Minute || diff < -2*time.Minute {
		return server.Unix(), true
	}
	return 0, false
}

func syncClockFromServer(server time.Time) {
	unix, ok := clockSyncNeeded(server, time.Now())
	if !ok || unix <= 0 {
		return
	}
	_ = exec.Command("/bin/date", "-u", "-s", "@"+strconv.FormatInt(unix, 10)).Run()
}
