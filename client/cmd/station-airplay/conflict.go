package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// isReceiverInvocation reports whether argv belongs to a process providing AirPlay.
func isReceiverInvocation(args []string) bool {
	if len(args) == 0 || args[0] == "" {
		return false
	}
	switch filepath.Base(args[0]) {
	case "quasar-bridge", "station-airplay", "yagpt-station-airplay":
		return true
	}
	return false
}

// findOtherAudioReceiver looks for an already running AirPlay receiver.
// quasar-bridge v0.6.0+ embeds station-airplay and therefore uses the same
// TCP 7000 / UDP 319-320 ports; only one receiver per IP can work.
func findOtherAudioReceiver() string {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return ""
	}
	self := os.Getpid()
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == self {
			continue
		}
		raw, err := os.ReadFile("/proc/" + entry.Name() + "/cmdline")
		if err != nil || len(raw) == 0 {
			continue
		}
		args := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
		if isReceiverInvocation(args) {
			return fmt.Sprintf("pid %d: %s", pid, args[0])
		}
	}
	return ""
}
