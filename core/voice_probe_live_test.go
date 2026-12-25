package main

import (
	"context"
	"os"
	"testing"
	"time"
)

// Opt-in check of the virtual microphone route on the host PulseAudio/PipeWire:
// YAGPT_VOICE_BRIDGE=1 YAGPT_VOICE_BRIDGE_LIVE_TEST=1 go test -run TestVoiceBridgeProbeLive .
// It plays a synthetic tone into the input sink and captures it from the
// remap source. It does not need Chromium or ChatGPT and changes no defaults.
func TestVoiceBridgeProbeLive(t *testing.T) {
	if os.Getenv("YAGPT_VOICE_BRIDGE_LIVE_TEST") != "1" {
		t.Skip("live PulseAudio probe test is opt-in")
	}
	b := newVoiceBridge()
	if !b.enabled {
		t.Fatal("YAGPT_VOICE_BRIDGE=1 required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if !b.Ready(ctx) {
		t.Fatal("bridge not ready: run scripts/browser-voice-audio.py prepare")
	}
	res, err := b.probeRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK {
		t.Fatalf("virtual microphone route did not pass the tone: %+v", res)
	}
	t.Logf("route ok via %s, peak rms %.0f", res.Source, res.PeakRMS)
}

func TestVoiceBridgeRuntimeStatusLive(t *testing.T) {
	if os.Getenv("YAGPT_VOICE_BRIDGE_LIVE_TEST") != "1" {
		t.Skip("live PulseAudio status test is opt-in")
	}
	b := newVoiceBridge()
	if !b.enabled {
		t.Fatal("YAGPT_VOICE_BRIDGE=1 required")
	}
	st := b.browserStatus(context.Background())
	if msg, _ := st["browser_error"].(string); msg != "" {
		t.Fatalf("status failed on live PulseAudio: %s", msg)
	}
	if _, ok := st["browser_capture"].(bool); !ok {
		t.Fatalf("browser_capture missing: %+v", st)
	}
	if _, ok := st["browser_running"].(bool); !ok {
		t.Fatalf("browser_running missing: %+v", st)
	}
	t.Logf("status ok: %+v", st)
}
