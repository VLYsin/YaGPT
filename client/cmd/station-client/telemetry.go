package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type stationTelemetry struct {
	WakeListener   string `json:"wake_listener,omitempty"`
	WakeEvent      string `json:"wake_event,omitempty"`
	LightingState  string `json:"lighting_state,omitempty"`
	LightingDigest string `json:"lighting_digest,omitempty"`
	stationExtraMetrics
	WakeMode      string  `json:"wake_last_mode,omitempty"`
	WakeResult    string  `json:"wake_last_result,omitempty"`
	WakeElapsed   *int64  `json:"wake_last_elapsed_ms,omitempty"`
	Version       string  `json:"client_version"`
	Uptime        *uint64 `json:"uptime_s,omitempty"`
	RSS           *uint64 `json:"rss_kib,omitempty"`
	Available     *uint64 `json:"mem_available_kib,omitempty"`
	Muted         *bool   `json:"mic_muted,omitempty"`
	Capture       *bool   `json:"capture_running,omitempty"`
	Busy          *bool   `json:"audio_busy,omitempty"`
	JobsReady     *bool   `json:"jobs_ready,omitempty"`
	DialogReady   *bool   `json:"dialog_ready,omitempty"`
	ExplicitReady *bool   `json:"explicit_listen_ready,omitempty"`
}

func smallMetricFile(path string) string {
	f, e := os.Open(path)
	if e != nil {
		return ""
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 8193))
	if e != nil || len(b) > 8192 {
		return ""
	}
	return string(b)
}
func telemetryKiB(s, key string) *uint64 {
	for _, l := range strings.Split(s, "\n") {
		f := strings.Fields(l)
		if len(f) == 3 && f[0] == key+":" && f[2] == "kB" {
			n, e := strconv.ParseUint(f[1], 10, 64)
			if e == nil && n <= 1<<34 {
				return &n
			}
		}
	}
	return nil
}
func telemetryPCM(s string) *bool {
	v := false
	s = strings.TrimSpace(s)
	if s == "closed" {
		return &v
	}
	for _, l := range strings.Split(s, "\n") {
		f := strings.Fields(l)
		if len(f) != 2 || f[0] != "state:" {
			continue
		}
		switch f[1] {
		case "RUNNING", "DRAINING":
			v = true
			return &v
		case "OPEN", "SETUP", "PREPARED", "XRUN", "PAUSED", "SUSPENDED", "DISCONNECTED":
			return &v
		}
	}
	return nil
}
func collectStationTelemetry(read func(string) string) stationTelemetry {
	t := stationTelemetry{Version: clientVersion}
	if f := strings.Fields(read("/proc/uptime")); len(f) > 0 {
		whole, frac, dot := strings.Cut(f[0], ".")
		valid := whole != ""
		if dot {
			if frac == "" {
				valid = false
			}
			for _, c := range frac {
				if c < '0' || c > '9' {
					valid = false
				}
			}
		}
		if n, e := strconv.ParseUint(whole, 10, 64); valid && e == nil && n <= 3155760000 {
			t.Uptime = &n
		}
	}
	t.RSS = telemetryKiB(read("/proc/self/status"), "VmRSS")
	t.Available = telemetryKiB(read("/proc/meminfo"), "MemAvailable")
	if strings.TrimSpace(read("/sys/class/gpio/gpio414/direction")) == "in" {
		switch s := strings.TrimSpace(read(micPath)); s {
		case "0", "1":
			v := s == "0"
			t.Muted = &v
		}
	}
	a := telemetryPCM(read("/proc/asound/card0/pcm0c/sub0/status"))
	b := telemetryPCM(read("/proc/asound/card0/pcm1c/sub0/status"))
	if a != nil && b != nil {
		v := *a && *b
		t.Capture = &v
	} else if (a != nil && !*a) || (b != nil && !*b) {
		v := false
		t.Capture = &v
	}
	// Anything other than closed on a known playback stream means hardware is occupied.
	p := strings.TrimSpace(read(playbackPath))
	if telemetryPCM(p) != nil {
		v := p != "closed"
		t.Busy = &v
	}
	return t
}
func (c *client) statusWithTelemetry(ctx context.Context) (heartbeat, error) {
	var h heartbeat
	metrics := collectStationTelemetry(smallMetricFile)
	c.wake.report(&metrics, time.Now())
	if v := c.lighting.Load(); v != nil {
		metrics.LightingState = v.State
		metrics.LightingDigest = v.Digest
	}
	j := c.jobsReady.Load()
	metrics.JobsReady = &j
	ready := j && metrics.Muted != nil && !*metrics.Muted && metrics.Capture != nil && *metrics.Capture && metrics.Busy != nil && !*metrics.Busy && explicitPing("ping")

	metrics.ExplicitReady = &ready
	dialog := ready && explicitPing("ping-dialog")
	metrics.DialogReady = &dialog
	metrics.stationExtraMetrics = c.metrics.collect(smallMetricFile, time.Now())
	if d, ok := lastWakeStatus(time.Now()); ok {
		metrics.WakeMode = d.Mode
		metrics.WakeResult = d.Result
		metrics.WakeElapsed = &d.ElapsedMS
	}
	start := time.Now()
	e := c.json(ctx, "POST", "/heartbeat", metrics, &h)
	var x apiFailure
	if errors.As(e, &x) && (x.status == 404 || x.status == 405) {
		return c.status(ctx)
	}
	if e == nil && (h.ID != c.cfg.ID || h.Status != "ready") {
		e = errors.New("invalid heartbeat")
	}
	// After rollback to an older Core, send the legacy payload next time.
	if e == nil || errors.As(e, &x) && x.status == 400 {
		c.wake.enabled.Store(e == nil && h.WakeDiagnostics)
	}
	if e == nil {
		c.updateAlarmTone(h.AlarmTone)
		c.metrics.heartbeat(start, time.Now(), h.ServerTime)
	}
	return h, e
}

// The only action here is an authenticated local read-only readiness probe.
func explicitPing(op string) bool {
	if op != "ping" && op != "ping-dialog" {
		return false
	}
	const dir = "/tmp/yagpt-wake"
	st, e := os.Lstat(dir)
	if e != nil || !st.IsDir() || st.Mode().Perm() != 0700 {
		return false
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return false
	}
	if strings.TrimSpace(smallMetricFile(dir+"/supervisor.state")) != "READY" {
		return false
	}
	socket := dir + "/control.sock"
	st, e = os.Lstat(socket)
	if e != nil || st.Mode()&os.ModeSocket == 0 || st.Mode().Perm() != 0600 {
		return false
	}
	stat, ok = st.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return false
	}
	c, e := net.DialTimeout("unix", socket, 250*time.Millisecond)
	if e != nil {
		return false
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(400 * time.Millisecond))
	r := bufio.NewReader(io.LimitReader(c, 128))
	nonce, e := r.ReadString('\n')
	if e != nil || len(nonce) != 33 {
		return false
	}
	if _, e = hex.DecodeString(nonce[:32]); e != nil {
		return false
	}
	if _, e = fmt.Fprintf(c, "%s %s", op, nonce); e != nil {
		return false
	}
	line, e := r.ReadString('\n')
	return e == nil && line == "ok\n"
}
