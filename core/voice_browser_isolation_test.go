package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A directory prefix, URL, or extension path must never authorize handling
// another browser's audio. Exercise the real NUL-delimited /proc arguments.
func TestBrowserProfileIsolation(t *testing.T) {
	if _, err := os.Stat("/proc/self/cmdline"); err != nil {
		t.Skip("requires procfs")
	}
	dir := filepath.Join(t.TempDir(), "voice profile")
	for _, tc := range []struct {
		arg string
		own bool
	}{
		{"--user-data-dir=" + dir, true},
		{"--user-data-dir=" + dir + "/", true},
		{"--user-data-dir=" + dir + "-other", false},
		{"--load-extension=" + dir, false},
		{"https://example.invalid/?p=" + dir, false},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		cmd := exec.CommandContext(ctx, "sh", "-c", "read -r _", "chrome", tc.arg)
		stdin, err := cmd.StdinPipe()
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			cancel()
			t.Fatal(err)
		}
		got := chromiumPIDsWithProfile(dir)[cmd.Process.Pid]
		_ = stdin.Close()
		_ = cmd.Wait()
		cancel()
		if got != tc.own {
			t.Errorf("%s matched=%v want=%v", tc.arg, got, tc.own)
		}
	}
}

func TestBrowserStreamsAcrossPIDNamespaces(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "dedicated browser")
	t.Setenv("YAGPT_VOICE_PROFILE", profile)
	tag := fmt.Sprintf("%x", sha256.Sum256([]byte(profile)))
	stream := func(idx int, app, pid, id string) pactlStream {
		return pactlStream{Index: idx, Properties: map[string]string{"application.name": app, "application.process.id": pid, "yagpt.voice-profile": id}}
	}
	streams := []pactlStream{
		stream(1, "Google Chrome", "7000", tag),
		stream(2, "Chromium", "7001", tag+"9"),
		stream(3, "other", "7002", tag),
		stream(4, "Chromium", "7003", ""),
		stream(5, "Chromium", "7004", ""),
	}
	kept := filterBrowserStreams(streams, map[int]bool{7001: true, 7004: true})
	if len(kept) != 2 || kept[0].Index != 1 || kept[1].Index != 5 {
		t.Fatalf("expected tagged host stream and exact local PID only: %v", kept)
	}
}

func TestBrowserStatusReadOnly(t *testing.T) {
	dir := t.TempDir()
	profile := filepath.Join(dir, "browser")
	t.Setenv("YAGPT_VOICE_PROFILE", profile)
	tag := fmt.Sprintf("%x", sha256.Sum256([]byte(profile)))
	t.Setenv("TAG", tag)
	t.Setenv("PATH", dir)
	t.Setenv("CHANGES", filepath.Join(dir, "changes"))
	fixture := `#!/bin/sh
case "$*" in
"-f json list source-outputs") echo '[{"index":1,"source":6,"mute":true,"properties":{"application.process.id":"17","application.name":"Chromium","yagpt.voice-profile":"'${TAG}'"}}]';;
"-f json list sources") echo '[{"index":6,"name":"in_mic"}]';;
"-f json list sinks") echo '[{"index":7,"name":"out"}]';;
"-f json list sink-inputs") echo '[]';;
*) echo "$*" >>"$CHANGES";;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "pactl"), []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	b := &voiceBridge{enabled: true, inputSink: "in", outputSink: "out"}
	st := b.browserStatus(context.Background())
	if st["browser_running"] != true || st["browser_capture"] != false || st["browser_error"] != nil {
		t.Fatalf("muted dedicated browser not identified: %+v", st)
	}
	if raw, err := os.ReadFile(os.Getenv("CHANGES")); !os.IsNotExist(err) {
		t.Fatalf("GET modified PulseAudio: %s (%v)", strings.TrimSpace(string(raw)), err)
	}
}

func TestDedicatedBridgeStatusWhenGeminiIsDefault(t *testing.T) {
	c := testCore(t)
	t.Setenv("YAGPT_VOICE_ENGINE", "gemini_live")
	t.Setenv("YAGPT_GEMINI_KEY_FILE", filepath.Join(t.TempDir(), "absent"))
	c.voice = &voiceRouter{bridge: &voiceBridge{}}
	for _, tc := range []struct {
		query, mode string
		code        int
	}{
		{"", "gemini_live", 200}, {"?engine=gpt", "chatgpt_voice_app", 200}, {"?engine=other", "", 400},
	} {
		w := call(c, "GET", "/v1/voice/bridge/status"+tc.query, "", true)
		if w.Code != tc.code {
			t.Errorf("%q got %d want %d", tc.query, w.Code, tc.code)
			continue
		}
		var data struct {
			Mode string `json:"mode"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil || data.Mode != tc.mode {
			t.Errorf("%q mode=%q want %q err=%v", tc.query, data.Mode, tc.mode, err)
		}
	}
}
