package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const muteGPIORoot = "/sys/class/gpio/gpio414"

// Quasar used to export GPIO414 for the hardware mute switch. With Quasar
// stopped, the station client exports the same kernel GPIO interface itself
// (no driver changes) so micEnabled and the display gate keep working.
func ensureMuteGPIO() {
	if b, e := os.ReadFile(muteGPIORoot + "/direction"); e == nil {
		if strings.TrimSpace(string(b)) != "in" {
			_ = os.WriteFile(muteGPIORoot+"/direction", []byte("in\n"), 0200)
		}
		return
	}
	_ = os.WriteFile("/sys/class/gpio/export", []byte("414\n"), 0200)
	for i := 0; i < 20; i++ {
		if b, e := os.ReadFile(muteGPIORoot + "/direction"); e == nil {
			if strings.TrimSpace(string(b)) != "in" {
				_ = os.WriteFile(muteGPIORoot+"/direction", []byte("in\n"), 0200)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Quasar used to initialize the PDM microphone gain. Without it the mixer
// defaults to 0% and the array records silence. Set a sane gain only when it
// is still zero, preserving an explicit later adjustment.
func ensurePDMGain() {
	out, e := exec.Command("/usr/bin/amixer", "get", "PDM Gain").Output()
	if e != nil {
		return
	}
	s := string(out)
	if strings.Contains(s, "Mono: 0 ") || strings.Contains(s, "Mono: 0\n") {
		_ = exec.Command("/usr/bin/amixer", "sset", "PDM Gain", "40").Run()
	}
}

type stationClock struct {
	mu     sync.RWMutex
	zone   string
	last   string
	lastAt time.Time
}

func newStationClock() *stationClock { return &stationClock{zone: "Europe/Moscow"} }

func (c *stationClock) setZone(z string) {
	if z == "" {
		return
	}
	c.mu.Lock()
	c.zone = z
	c.mu.Unlock()
}

func (c *stationClock) currentZone() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.zone
}

func stationClockText(now time.Time, zone string) (string, error) {
	loc, e := time.LoadLocation(zone)
	if e != nil {
		return "", e
	}
	return now.In(loc).Format("1504"), nil
}

func parseClockClock(s string) (int, bool) {
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	h, m := 0, 0
	for i, r := range s {
		if i == 2 {
			continue
		}
		if r < '0' || r > '9' {
			return 0, false
		}
		if i < 2 {
			h = h*10 + int(r-'0')
		} else {
			m = m*10 + int(r-'0')
		}
	}
	if h > 23 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func clockBrightnessFor(now time.Time, zone, start, end string, day, night int, nightEnabled bool) int {
	if !nightEnabled {
		return day
	}
	startMin, ok1 := parseClockClock(start)
	endMin, ok2 := parseClockClock(end)
	if !ok1 || !ok2 || startMin == endMin {
		return day
	}
	loc, e := time.LoadLocation(zone)
	if e != nil {
		return day
	}
	lt := now.In(loc)
	cur := lt.Hour()*60 + lt.Minute()
	inNight := false
	if startMin < endMin {
		inNight = cur >= startMin && cur < endMin
	} else {
		inNight = cur >= startMin || cur < endMin
	}
	if inNight {
		return night
	}
	return day
}

func stationClockBrightness(stateDir string, now time.Time, zone string) int {
	p := filepath.Join(stateDir, "lighting-staged.json")
	f, e := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return clockBrightnessFor(now, zone, "22:00", "07:00", 54, 25, true)
	}
	defer f.Close()
	raw, e := bounded(f, 4096)
	if e != nil {
		return clockBrightnessFor(now, zone, "22:00", "07:00", 54, 25, true)
	}
	var v struct {
		Profile struct {
			ClockBrightness      int    `json:"clock_brightness"`
			NightEnabled         bool   `json:"night_enabled"`
			NightStart           string `json:"night_start"`
			NightEnd             string `json:"night_end"`
			NightClockBrightness int    `json:"night_clock_brightness"`
		} `json:"profile"`
	}
	v.Profile.ClockBrightness = 54
	v.Profile.NightEnabled = true
	v.Profile.NightStart = "22:00"
	v.Profile.NightEnd = "07:00"
	v.Profile.NightClockBrightness = 25
	if json.Unmarshal(raw, &v) != nil || v.Profile.ClockBrightness < 0 || v.Profile.ClockBrightness > 100 || v.Profile.NightClockBrightness < 0 || v.Profile.NightClockBrightness > 100 {
		return clockBrightnessFor(now, zone, "22:00", "07:00", 54, 25, true)
	}
	return clockBrightnessFor(now, zone, v.Profile.NightStart, v.Profile.NightEnd, v.Profile.ClockBrightness, v.Profile.NightClockBrightness, v.Profile.NightEnabled)
}

func alarmIndicatorActive(stateDir string) bool {
	raw, e := os.ReadFile(filepath.Join(stateDir, "alarms-cache.json"))
	if e != nil {
		return false
	}
	var c struct {
		Alarms []struct {
			Kind         string `json:"kind"`
			Acknowledged bool   `json:"acknowledged"`
		} `json:"alarms"`
	}
	if json.Unmarshal(raw, &c) != nil {
		return false
	}
	for _, a := range c.Alarms {
		if !a.Acknowledged && (a.Kind == "" || a.Kind == "alarm") {
			return true
		}
	}
	return false
}

func formatCountdown(seconds int64) string {
	if seconds < 0 {
		seconds = 0
	}
	if seconds >= 3600 {
		h := seconds / 3600
		if h > 99 {
			h = 99
		}
		m := (seconds % 3600) / 60
		return fmt.Sprintf("%02d%02d", h, m)
	}
	m := seconds / 60
	s := seconds % 60
	return fmt.Sprintf("%02d%02d", m, s)
}

func activeTimerText(stateDir string, now time.Time) (string, bool) {
	cache := loadCache(filepath.Join(stateDir, "alarms-cache.json"))
	var due time.Time
	var pausedSecs int64
	paused := false
	for _, a := range cache.Alarms {
		if a.Kind != "timer" || a.Acknowledged {
			continue
		}
		if a.Paused {
			if !paused || a.PausedRemainingSeconds < pausedSecs {
				pausedSecs = a.PausedRemainingSeconds
				paused = true
			}
			continue
		}
		t, e := time.Parse(time.RFC3339Nano, a.DueAt)
		if e != nil {
			continue
		}
		if due.IsZero() || t.Before(due) {
			due = t
		}
	}
	if paused {
		return formatCountdown(pausedSecs), true
	}
	if due.IsZero() {
		return "", false
	}
	remaining := int64(due.Sub(now).Seconds())
	if remaining < 0 {
		remaining = 0
	}
	return formatCountdown(remaining), true
}

func (c *stationClock) apply(ctx context.Context, stateDir string) {
	now := time.Now()
	if now.Year() < 2024 {
		// Before chrony steps the clock, 1970 in Moscow looks like 03:00.
		// Keep the previous valid frame instead of showing a wrong time.
		return
	}
	zone := c.currentZone()
	var text string
	if tt, ok := activeTimerText(stateDir, now); ok {
		text = tt
	} else {
		var e error
		text, e = stationClockText(now, zone)
		if e != nil {
			return
		}
	}
	args := []string{"leds", "profile", "apply", "--clock", text, "--clock-brightness", strconv.Itoa(stationClockBrightness(stateDir, now, zone)), "--no-ring"}
	if alarmIndicatorActive(stateDir) {
		args = append(args, "--alarm")
	}
	key := strings.Join(args, "\x00")
	if key == c.last && time.Since(c.lastAt) < 5*time.Second {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, stationDisplayBin, args...)
	if cmd.Run() != nil {
		return
	}
	c.last = key
	c.lastAt = time.Now()
}

func (c *stationClock) bootSplash(ctx context.Context, stateDir string) {
	b := stationClockBrightness(stateDir, time.Now(), c.currentZone())
	if b < 54 {
		b = 54
	}
	brightness := strconv.Itoa(b)
	for _, text := range []string{"YAGP", "AGPT", "CORE"} {
		tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_ = exec.CommandContext(tctx, stationDisplayBin, "leds", "profile", "apply", "--clock", text, "--clock-brightness", brightness, "--no-separator").Run()
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-time.After(1100 * time.Millisecond):
		}
	}
}

func (c *stationClock) run(ctx context.Context, stateDir string) {
	ensureMuteGPIO()
	ensurePDMGain()
	c.bootSplash(ctx, stateDir)
	c.apply(ctx, stateDir)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.apply(ctx, stateDir)
		}
	}
}
