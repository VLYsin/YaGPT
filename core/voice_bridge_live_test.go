package main

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Opt-in plumbing check against the host PulseAudio/PipeWire server:
// YAGPT_VOICE_BRIDGE_LIVE_TEST=1 go test -run TestVoiceBridgeLive ./...
// It verifies paplay/parec and onset/silence capture, not the browser or ChatGPT.
func TestVoiceBridgeLive(t *testing.T) {
	if os.Getenv("YAGPT_VOICE_BRIDGE_LIVE_TEST") != "1" {
		t.Skip("live PulseAudio bridge test is opt-in")
	}
	b := newVoiceBridge()
	if !b.enabled {
		t.Fatal("YAGPT_VOICE_BRIDGE=1 required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if !b.Ready(ctx) {
		t.Fatal("bridge not ready: run scripts/browser-voice-audio.py prepare")
	}
	// Synthetic reply: 1 s 440 Hz tone written to the output sink monitor.
	tone := encodePCMWAV(tonePCM(440, 1600), bridgeRate)
	dir := t.TempDir()
	reply := filepath.Join(dir, "reply.wav")
	if err := os.WriteFile(reply, tone, 0600); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(900 * time.Millisecond)
		_ = exec.CommandContext(ctx, "paplay", "--device="+b.outputSink, reply).Run()
	}()
	// Capture only: the browser route check (Exchange) is covered by
	// TestVoiceBridgeProbeLive and needs a running dedicated Chromium.
	out, err := b.capture(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := validWav(out, false); err != nil {
		t.Fatal(err)
	}
	if len(out) < 44+16000 {
		t.Fatalf("captured too little audio: %d", len(out))
	}
}

func tonePCM(hz, ms int) []byte {
	n := bridgeRate * ms / 1000
	out := make([]byte, n*2)
	for i := 0; i < n; i++ {
		v := int16(12000 * sin2Pi(float64(hz)*float64(i)/float64(bridgeRate)))
		out[i*2] = byte(v)
		out[i*2+1] = byte(v >> 8)
	}
	return out
}

func sin2Pi(x float64) float64 { return math.Sin(2 * math.Pi * x) }
