package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var errVoiceBridgeNoBrowser = errors.New("voice bridge: нет активного захвата микрофона в выделенном браузере")

func browserProfilePath() string {
	if v := strings.TrimSpace(os.Getenv("YAGPT_VOICE_PROFILE")); v != "" {
		return v
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "yagpt", "chatgpt-voice-profile")
}

// pactlStream is one entry from `pactl -f json list source-outputs|sink-inputs`.
type pactlStream struct {
	Index      int               `json:"index"`
	Source     int               `json:"source"`
	Sink       int               `json:"sink"`
	Mute       bool              `json:"mute"`
	Corked     bool              `json:"corked"`
	Properties map[string]string `json:"properties"`
}

type pactlDevice struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
	Mute  bool   `json:"mute"`
}

// chromiumPIDsWithProfile scans /proc for browser processes using the dedicated profile.
func chromiumPIDsWithProfile(profile string) map[int]bool {
	pids := map[int]bool{}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return pids
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		raw, err := os.ReadFile("/proc/" + e.Name() + "/cmdline")
		if err != nil {
			continue
		}
		if bytes.Contains(raw, []byte(profile)) {
			pids[pid] = true
		}
	}
	return pids
}

// filterBrowserStreams keeps Chromium streams whose process uses our profile.
func filterBrowserStreams(streams []pactlStream, pids map[int]bool) []pactlStream {
	var out []pactlStream
	for _, s := range streams {
		if !strings.Contains(strings.ToLower(s.Properties["application.name"]), "chrom") {
			continue
		}
		pid, err := strconv.Atoi(s.Properties["application.process.id"])
		if err != nil || !pids[pid] {
			continue
		}
		out = append(out, s)
	}
	return out
}

func runPactl(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "pactl", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	return out, nil
}

// prepareBrowserAudio restores routing and unmute for the dedicated browser's
// PulseAudio streams. Global defaults and other browser profiles are untouched.
func (b *voiceBridge) prepareBrowserAudioWith(ctx context.Context, run func(args ...string) ([]byte, error), pids map[int]bool) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	rawCaps, err := run("-f", "json", "list", "source-outputs")
	if err != nil {
		return false, err
	}
	var allCaps []pactlStream
	if err := json.Unmarshal(rawCaps, &allCaps); err != nil {
		return false, errors.New("voice bridge: invalid source-outputs JSON")
	}
	caps := filterBrowserStreams(allCaps, pids)
	if len(caps) == 0 {
		return false, nil
	}
	rawSources, err := run("-f", "json", "list", "sources")
	if err != nil {
		return false, err
	}
	var sources []pactlDevice
	if err := json.Unmarshal(rawSources, &sources); err != nil {
		return false, errors.New("voice bridge: invalid sources JSON")
	}
	// Prefer the remap source (a normal microphone visible to Chromium); fall back to the monitor.
	monitor := b.inputSink + ".monitor"
	captureSource := monitor
	sourceIndex := -1
	for _, s := range sources {
		if s.Name == b.inputSink+"_mic" {
			captureSource = s.Name
			sourceIndex = s.Index
			if s.Mute {
				return false, errors.New("voice bridge: виртуальный микрофон " + captureSource + " заглушён")
			}
			break
		}
	}
	if sourceIndex < 0 {
		for _, s := range sources {
			if s.Name == monitor {
				if s.Mute {
					return false, errors.New("voice bridge: виртуальный микрофон " + monitor + " заглушён")
				}
				sourceIndex = s.Index
				break
			}
		}
	}
	if sourceIndex < 0 {
		return false, errors.New("voice bridge: источник " + b.inputSink + "_mic или " + monitor + " не найден")
	}
	rawSinks, err := run("-f", "json", "list", "sinks")
	if err != nil {
		return false, err
	}
	var sinks []pactlDevice
	if err := json.Unmarshal(rawSinks, &sinks); err != nil {
		return false, errors.New("voice bridge: invalid sinks JSON")
	}
	sinkIndex := -1
	for _, s := range sinks {
		if s.Name == b.outputSink {
			sinkIndex = s.Index
			break
		}
	}
	if sinkIndex < 0 {
		return false, errors.New("voice bridge: устройство вывода " + b.outputSink + " не найдено")
	}
	rawInputs, err := run("-f", "json", "list", "sink-inputs")
	if err != nil {
		return false, err
	}
	var allInputs []pactlStream
	if err := json.Unmarshal(rawInputs, &allInputs); err != nil {
		return false, errors.New("voice bridge: invalid sink-inputs JSON")
	}
	active := false
	for _, c := range caps {
		if c.Source != sourceIndex {
			if _, err := run("move-source-output", strconv.Itoa(c.Index), captureSource); err != nil {
				return false, err
			}
		}
		if c.Mute {
			if _, err := run("set-source-output-mute", strconv.Itoa(c.Index), "0"); err != nil {
				return false, err
			}
		}
		if !c.Corked {
			active = true
		}
	}
	for _, in := range filterBrowserStreams(allInputs, pids) {
		if in.Sink != sinkIndex {
			if _, err := run("move-sink-input", strconv.Itoa(in.Index), b.outputSink); err != nil {
				return false, err
			}
		}
		if in.Mute {
			if _, err := run("set-sink-input-mute", strconv.Itoa(in.Index), "0"); err != nil {
				return false, err
			}
		}
	}
	return active, nil
}

func (b *voiceBridge) prepareBrowserAudio(ctx context.Context) (bool, error) {
	return b.prepareBrowserAudioWith(ctx, runPactl, chromiumPIDsWithProfile(browserProfilePath()))
}

// waitForBrowserAudio re-checks the dedicated browser routing for a short while,
// like the Alisa voice controller: Chromium may recreate or resume its capture
// stream right as a turn starts.
func (b *voiceBridge) waitForBrowserAudio(ctx context.Context, timeout time.Duration) (bool, error) {
	return waitForBrowserAudioWith(ctx, timeout, b.prepareBrowserAudio)
}

func waitForBrowserAudioWith(ctx context.Context, timeout time.Duration, probe func(context.Context) (bool, error)) (bool, error) {
	deadline := time.Now().Add(timeout)
	for {
		active, err := probe(ctx)
		if err != nil {
			return false, err
		}
		if active || !time.Now().Before(deadline) {
			return active, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// muteBrowserStreams silences only the dedicated browser's capture streams for
// the duration of a synthetic route probe, so the tone is not sent to ChatGPT.
// It returns the stream indexes it muted; they must be restored afterwards.
func muteBrowserStreamsWith(run func(args ...string) ([]byte, error), pids map[int]bool) []int {
	raw, err := run("-f", "json", "list", "source-outputs")
	if err != nil {
		return nil
	}
	var caps []pactlStream
	if json.Unmarshal(raw, &caps) != nil {
		return nil
	}
	var muted []int
	for _, c := range filterBrowserStreams(caps, pids) {
		if c.Mute {
			continue
		}
		if _, err := run("set-source-output-mute", strconv.Itoa(c.Index), "1"); err == nil {
			muted = append(muted, c.Index)
		}
	}
	return muted
}

func unmuteBrowserStreamsWith(run func(args ...string) ([]byte, error), indexes []int) {
	for _, idx := range indexes {
		_, _ = run("set-source-output-mute", strconv.Itoa(idx), "0")
	}
}

func (b *voiceBridge) muteBrowserStreams() []int {
	return muteBrowserStreamsWith(runPactl, chromiumPIDsWithProfile(browserProfilePath()))
}

func unmuteBrowserStreams(indexes []int) {
	unmuteBrowserStreamsWith(runPactl, indexes)
}

// browserStatus reports best-effort bridge diagnostics for /v1/voice/bridge/status.
func (b *voiceBridge) browserStatus(ctx context.Context) map[string]any {
	profile := browserProfilePath()
	out := map[string]any{"browser_profile": profile, "browser_running": len(chromiumPIDsWithProfile(profile)) > 0}
	if b == nil || !b.enabled {
		out["browser_capture"] = false
		return out
	}
	active, err := b.prepareBrowserAudio(ctx)
	out["browser_capture"] = active
	if err != nil {
		out["browser_error"] = safeBridgeError(err)
	}
	return out
}

// safeBridgeError exposes only our own constant labels (with the "voice bridge: "
// prefix); raw pactl stderr and unexpected errors never leave the process.
func safeBridgeError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if strings.HasPrefix(msg, "voice bridge: ") && len(msg) <= 160 {
		return msg
	}
	return "voice bridge: audio device operation failed"
}
