package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

// Match only the value of Chromium's user-data-dir switch. A URL, an
// extension or a sibling directory can also contain the profile path.
func hasBrowserProfile(cmdline []byte, profile string) bool {
	if !filepath.IsAbs(profile) || !bytes.Contains(cmdline, []byte("--user-data-dir")) {
		return false
	}
	args := bytes.Split(cmdline, []byte{0})
	var matched bool
	for i := 1; i < len(args); i++ {
		arg := string(args[i])
		if arg == "--" {
			break
		}
		dir, ok := strings.CutPrefix(arg, "--user-data-dir=")
		if arg == "--user-data-dir" && i+1 < len(args) {
			i++
			dir, ok = string(args[i]), true
		}
		if ok {
			if matched || !filepath.IsAbs(dir) || filepath.Clean(dir) != filepath.Clean(profile) {
				return false
			}
			matched = true
		}
	}
	return matched
}

// The launcher marks the isolated browser's Pulse streams so Core in Docker
// does not need the host PID namespace or a mounted browser profile. This is
// a routing label, not a credential. Never downgrade a mismatched tag to PID.
func browserProfileTag(profile string) string {
	h := sha256.Sum256([]byte(profile))
	return hex.EncodeToString(h[:])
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
		if hasBrowserProfile(raw, profile) {
			pids[pid] = true
		}
	}
	return pids
}

// filterBrowserStreams keeps Chromium streams whose process uses our profile.
func filterBrowserStreams(streams []pactlStream, pids map[int]bool) []pactlStream {
	var out []pactlStream
	tag := browserProfileTag(browserProfilePath())
	for _, s := range streams {
		if !strings.Contains(strings.ToLower(s.Properties["application.name"]), "chrom") {
			continue
		}
		pid, err := strconv.Atoi(s.Properties["application.process.id"])
		if err != nil || pid <= 0 {
			continue
		}
		if id := s.Properties["yagpt.voice-profile"]; id != "" {
			if id != tag {
				continue
			}
		} else if !pids[pid] {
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

type pactlCommand func(args ...string) ([]byte, error)

func browserCaptures(run pactlCommand, pids map[int]bool) ([]pactlStream, error) {
	raw, err := run("-f", "json", "list", "source-outputs")
	if err != nil {
		return nil, err
	}
	var caps []pactlStream
	if json.Unmarshal(raw, &caps) != nil {
		return nil, errors.New("voice bridge: invalid source-outputs JSON")
	}
	return filterBrowserStreams(caps, pids), nil
}

func (b *voiceBridge) browserMicrophone(run pactlCommand) (pactlDevice, error) {
	raw, err := run("-f", "json", "list", "sources")
	if err != nil {
		return pactlDevice{}, err
	}
	var sources []pactlDevice
	if json.Unmarshal(raw, &sources) != nil {
		return pactlDevice{}, errors.New("voice bridge: invalid sources JSON")
	}
	// Prefer the normal Chromium-visible remap. A muted remap is not
	// permission to bypass it via the monitor.
	for _, name := range []string{b.inputSink + "_mic", b.inputSink + ".monitor"} {
		for _, s := range sources {
			if s.Name == name {
				if s.Mute {
					return pactlDevice{}, errors.New("voice bridge: виртуальный микрофон заглушён")
				}
				return s, nil
			}
		}
	}
	return pactlDevice{}, errors.New("voice bridge: виртуальный микрофон не найден")
}

// prepareBrowserAudio restores routing and unmute for the dedicated browser's
// PulseAudio streams before a voice turn. GET status never calls this.
func (b *voiceBridge) prepareBrowserAudioWith(ctx context.Context, run pactlCommand, pids map[int]bool) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	caps, err := browserCaptures(run, pids)
	if err != nil || len(caps) == 0 {
		return false, err
	}
	mic, err := b.browserMicrophone(run)
	if err != nil {
		return false, err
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
		return false, errors.New("voice bridge: устройство вывода не найдено")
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
		if c.Source != mic.Index {
			if _, err := run("move-source-output", strconv.Itoa(c.Index), mic.Name); err != nil {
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
func muteBrowserStreamsWith(run pactlCommand, pids map[int]bool) []int {
	caps, err := browserCaptures(run, pids)
	if err != nil {
		return nil
	}
	muted := make([]int, 0, len(caps))
	for _, c := range caps {
		if c.Mute {
			continue
		}
		if _, err := run("set-source-output-mute", strconv.Itoa(c.Index), "1"); err != nil {
			unmuteBrowserStreamsWith(run, muted)
			return nil
		}
		muted = append(muted, c.Index)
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
	pids := chromiumPIDsWithProfile(profile)
	out := map[string]any{"browser_profile": profile, "browser_running": len(pids) > 0, "browser_capture": false}
	if b == nil || !b.enabled || ctx.Err() != nil {
		return out
	}
	caps, err := browserCaptures(runPactl, pids)
	if err != nil {
		out["browser_error"] = safeBridgeError(err)
		return out
	}
	if len(caps) == 0 {
		return out
	}
	out["browser_running"] = true
	mic, err := b.browserMicrophone(runPactl)
	if err != nil {
		out["browser_error"] = safeBridgeError(err)
		return out
	}
	for _, c := range caps {
		if !c.Corked && !c.Mute && c.Source == mic.Index {
			out["browser_capture"] = true
			break
		}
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
