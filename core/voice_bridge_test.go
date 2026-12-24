package main

import (
	"context"
	"testing"
)

func TestVoiceBridgeDisabled(t *testing.T) {
	b := &voiceBridge{enabled: false, inputSink: "yagpt_voice_input", outputSink: "yagpt_voice_output"}
	if b.Ready(context.Background()) {
		t.Fatal("disabled bridge reported ready")
	}
	if _, e := b.Exchange(context.Background(), turnWAV()); e != errVoiceBridgeUnavailable {
		t.Fatalf("unexpected error: %v", e)
	}
}

func TestVoiceBridgeWAVAndLevel(t *testing.T) {
	wav := encodePCMWAV(make([]byte, 6400), bridgeRate)
	if e := validWav(wav, false); e != nil {
		t.Fatal(e)
	}
	if e := validWav(wav, true); e != nil {
		t.Fatal(e)
	}
	if rms16(make([]byte, 640)) != 0 {
		t.Fatal("silence has nonzero RMS")
	}
	loud := []byte{0x00, 0x40, 0x00, 0x40} // 16384 twice
	if rms16(loud) != 16384 {
		t.Fatalf("unexpected RMS: %v", rms16(loud))
	}
	if _, e := (&voiceBridge{enabled: true}).Exchange(context.Background(), []byte("bad")); e != errWav {
		t.Fatalf("expected wav error, got %v", e)
	}
}
