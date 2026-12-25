package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCategoryVolumes(t *testing.T) {
	dir := t.TempDir()
	v := 30
	if _, got, e := updateCategoryVolume(dir, "volume_set", "music", &v); e != nil || got != 30 {
		t.Fatal(got, e)
	}
	if _, got, e := updateCategoryVolume(dir, "volume_up", "music", nil); e != nil || got != 40 {
		t.Fatal(got, e)
	}
	alarm := 60
	if _, got, e := updateCategoryVolume(dir, "volume_set", "alarm", &alarm); e != nil || got != 60 {
		t.Fatal(got, e)
	}
	if msg, got, e := updateCategoryVolume(dir, "volume_get", "speech", nil); e != nil || got != 100 || !strings.Contains(msg, "ассистента") {
		t.Fatal(msg, got, e)
	}
	if categoryVolume(dir, "music") != 40 || categoryVolume(dir, "alarm") != 60 || categoryVolume(dir, "speech") != 100 {
		t.Fatal("category values mismatch")
	}
	// Separate categories must not change each other or ALSA Master.
	if _, _, e := updateCategoryVolume(dir, "volume_set", "unknown", &v); e == nil {
		t.Fatal("unknown target accepted")
	}
	st, e := os.Stat(filepath.Join(dir, "volumes.json"))
	if e != nil || st.Mode().Perm() != 0600 {
		t.Fatal("volume store permissions", e)
	}
	// Defaults are 100 and do not require a file.
	if got := categoryVolume(t.TempDir(), "music"); got != 100 {
		t.Fatal(got)
	}
}

func TestScaleWAVPCMAndPipeline(t *testing.T) {
	// Minimal 16-bit mono PCM WAV with one sample value 10000.
	wav := make([]byte, 44+2)
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1)
	binary.LittleEndian.PutUint16(wav[22:], 1)
	binary.LittleEndian.PutUint32(wav[24:], 16000)
	binary.LittleEndian.PutUint16(wav[32:], 2)
	binary.LittleEndian.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], 2)
	binary.LittleEndian.PutUint16(wav[44:], uint16(int16(10000)))
	out := scaleWAVPCM(wav, 30)
	if got := int16(binary.LittleEndian.Uint16(out[44:])); got != 3000 {
		t.Fatal(got)
	}
	if got := int16(binary.LittleEndian.Uint16(wav[44:])); got != 10000 {
		t.Fatal("input WAV mutated", got)
	}
	if out := scaleWAVPCM(wav, 100); &out[0] != &wav[0] {
		t.Fatal("100% should not copy")
	}
	if pipe := gstMusicPipeline(30); !strings.Contains(pipe, "volume volume=0.3000") || !strings.Contains(pipe, "alsasink device=default") {
		t.Fatal(pipe)
	}
	if pipe := gstMusicPipeline(0); !strings.Contains(pipe, "volume volume=0.0000") {
		t.Fatal(pipe)
	}
	if pipe := gstMusicPipeline(100); strings.Contains(pipe, " ! volume ") || !strings.HasSuffix(pipe, "alsasink device=default") {
		t.Fatal("default 100% pipeline changed", pipe)
	}
}

func TestGstMusicPipelineForAAC(t *testing.T) {
	pipe := gstMusicPipelineFor("audio/mp4", 30)
	for _, want := range []string{"fdsrc fd=0", "qtdemux", "aacparse", "faad", "volume volume=0.3000", "alsasink device=default"} {
		if !strings.Contains(pipe, want) {
			t.Fatalf("AAC pipeline missing %q: %s", want, pipe)
		}
	}
	if full := gstMusicPipelineFor("audio/mp4", 100); strings.Contains(full, " ! volume ") || !strings.Contains(full, "faad") {
		t.Fatalf("AAC full-volume pipeline: %s", full)
	}
}

func TestSpeechGainPercent(t *testing.T) {
	for _, tc := range []struct{ in, want int }{{0, 0}, {1, 0}, {30, 9}, {50, 25}, {70, 49}, {100, 100}, {120, 100}, {-5, 0}} {
		if got := speechGainPercent(tc.in); got != tc.want {
			t.Fatalf("speechGainPercent(%d)=%d want %d", tc.in, got, tc.want)
		}
	}
}
