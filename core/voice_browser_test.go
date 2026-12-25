package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPrepareBrowserAudioRoutesStreams(t *testing.T) {
	b := &voiceBridge{enabled: true, inputSink: "yagpt_voice_input", outputSink: "yagpt_voice_output"}
	var calls []string
	run := func(args ...string) ([]byte, error) {
		key := strings.Join(args, " ")
		calls = append(calls, key)
		switch key {
		case "-f json list source-outputs":
			return []byte(`[{"index":10,"source":99,"mute":true,"corked":false,"properties":{"application.name":"Chromium","application.process.id":"123"}},{"index":11,"source":99,"mute":true,"corked":false,"properties":{"application.name":"Chromium","application.process.id":"999"}}]`), nil
		case "-f json list sources":
			return []byte(`[{"index":5,"name":"yagpt_voice_input.monitor","mute":false},{"index":6,"name":"yagpt_voice_input_mic","mute":false}]`), nil
		case "-f json list sinks":
			return []byte(`[{"index":7,"name":"yagpt_voice_output","mute":false}]`), nil
		case "-f json list sink-inputs":
			return []byte(`[{"index":20,"sink":1,"mute":true,"properties":{"application.name":"Chromium","application.process.id":"123"}}]`), nil
		}
		return nil, nil
	}
	active, err := b.prepareBrowserAudioWith(context.Background(), run, map[int]bool{123: true})
	if err != nil || !active {
		t.Fatalf("active=%v err=%v", active, err)
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"move-source-output 10 yagpt_voice_input_mic",
		"set-source-output-mute 10 0",
		"move-sink-input 20 yagpt_voice_output",
		"set-sink-input-mute 20 0",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing call %q in\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "move-source-output 11") {
		t.Fatal("foreign browser profile stream was touched")
	}
}

func TestPrepareBrowserAudioNoStreams(t *testing.T) {
	b := &voiceBridge{enabled: true, inputSink: "yagpt_voice_input", outputSink: "yagpt_voice_output"}
	run := func(args ...string) ([]byte, error) { return []byte(`[]`), nil }
	active, err := b.prepareBrowserAudioWith(context.Background(), run, map[int]bool{})
	if err != nil || active {
		t.Fatalf("active=%v err=%v", active, err)
	}
}

func TestPrepareBrowserAudioMutedInputSource(t *testing.T) {
	b := &voiceBridge{enabled: true, inputSink: "yagpt_voice_input", outputSink: "yagpt_voice_output"}
	run := func(args ...string) ([]byte, error) {
		switch strings.Join(args, " ") {
		case "-f json list source-outputs":
			return []byte(`[{"index":10,"source":5,"mute":false,"corked":false,"properties":{"application.name":"Chromium","application.process.id":"123"}}]`), nil
		case "-f json list sources":
			return []byte(`[{"index":5,"name":"yagpt_voice_input.monitor","mute":false},{"index":6,"name":"yagpt_voice_input_mic","mute":true}]`), nil
		}
		return []byte(`[]`), nil
	}
	if _, err := b.prepareBrowserAudioWith(context.Background(), run, map[int]bool{123: true}); err == nil {
		t.Fatal("expected muted virtual source error")
	}
}

func TestSafeBridgeError(t *testing.T) {
	if got := safeBridgeError(nil); got != "" {
		t.Fatalf("nil error became %q", got)
	}
	if got := safeBridgeError(errors.New("voice bridge: виртуальный микрофон заглушён")); got != "voice bridge: виртуальный микрофон заглушён" {
		t.Fatalf("own label lost: %q", got)
	}
	if got := safeBridgeError(errors.New("Connection failure: Connection refused (raw pactl stderr)")); got != "voice bridge: audio device operation failed" {
		t.Fatalf("raw stderr leaked: %q", got)
	}
}

func TestWaitForBrowserAudio(t *testing.T) {
	calls := 0
	active, err := waitForBrowserAudioWith(context.Background(), 300*time.Millisecond, func(context.Context) (bool, error) {
		calls++
		return calls >= 3, nil
	})
	if err != nil || !active || calls != 3 {
		t.Fatalf("active=%v err=%v calls=%d", active, err, calls)
	}
	fail := errors.New("voice bridge: виртуальный микрофон заглушён")
	if _, err := waitForBrowserAudioWith(context.Background(), time.Second, func(context.Context) (bool, error) {
		return false, fail
	}); !errors.Is(err, fail) {
		t.Fatalf("expected immediate error, got %v", err)
	}
	start := time.Now()
	active, err = waitForBrowserAudioWith(context.Background(), 200*time.Millisecond, func(context.Context) (bool, error) {
		return false, nil
	})
	if err != nil || active || time.Since(start) < 150*time.Millisecond {
		t.Fatalf("timeout: active=%v err=%v elapsed=%v", active, err, time.Since(start))
	}
}

func TestProbeMutesDedicatedBrowserOnly(t *testing.T) {
	var calls []string
	run := func(args ...string) ([]byte, error) {
		key := strings.Join(args, " ")
		calls = append(calls, key)
		switch key {
		case "-f json list source-outputs":
			return []byte(`[{"index":10,"source":5,"mute":false,"corked":false,"properties":{"application.name":"Chromium","application.process.id":"123"}},{"index":11,"source":5,"mute":true,"corked":false,"properties":{"application.name":"Chromium","application.process.id":"123"}},{"index":12,"source":5,"mute":false,"corked":false,"properties":{"application.name":"Chromium","application.process.id":"999"}}]`), nil
		}
		return nil, nil
	}
	muted := muteBrowserStreamsWith(run, map[int]bool{123: true})
	if len(muted) != 1 || muted[0] != 10 {
		t.Fatalf("muted=%v calls=%v", muted, calls)
	}
	unmuteBrowserStreamsWith(run, muted)
	joined := strings.Join(calls, "\n")
	if !strings.Contains(joined, "set-source-output-mute 10 1") || !strings.Contains(joined, "set-source-output-mute 10 0") {
		t.Fatalf("missing mute/unmute calls:\n%s", joined)
	}
	if strings.Contains(joined, " 11 ") || strings.Contains(joined, " 12 ") {
		t.Fatalf("already muted or foreign stream touched:\n%s", joined)
	}
}
