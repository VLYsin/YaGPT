//go:build wakecorpus

package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"yagpt-client/internal/spotter"
)

// Replay an external labeled corpus through the same VAD, detector and action
// rules as the worker. Print aggregate counts, never paths, speech or labels
// supplied as arbitrary free text. No microphone, server or player is used.
func TestWakeCorpus(t *testing.T) {
	manifest := os.Getenv("YAGPT_WAKE_CORPUS")
	if !filepath.IsAbs(manifest) {
		t.Fatal("set YAGPT_WAKE_CORPUS to an absolute manifest.jsonl path")
	}
	if _, err := os.Lstat(stationDisplayBin); !os.IsNotExist(err) {
		t.Fatal("run the corpus test on a development machine, not a station")
	}
	old := currentLogLevel.Load()
	defer currentLogLevel.Store(old)
	setLogLevel("error")
	net, err := spotter.Load("../../../core/scripts/wake-custom/model.tflite")
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(filepath.Dir(manifest))
	if err != nil {
		t.Fatal("cannot open corpus directory")
	}
	defer root.Close()
	f, err := root.Open(filepath.Base(manifest))
	if err != nil {
		t.Fatal("cannot open corpus manifest")
	}
	defer f.Close()
	dir := t.TempDir()
	c := client{cfg: config{StateDir: dir}}
	cache := alarmCache{Alarms: []scheduledAlarm{
		{ID: "running", Kind: "timer", DueAt: "2030-01-01T04:06:06Z"},
		{ID: "paused", Kind: "timer", DueAt: "2030-01-01T04:07:06Z", Paused: true},
	}}
	if err := saveCache(filepath.Join(dir, "alarms-cache.json"), cache); err != nil {
		t.Fatal(err)
	}
	command := filepath.Join(dir, "alarm-command")
	var count int
	load := func(path string) []byte {
		t.Helper()
		if filepath.IsAbs(path) {
			path, err = filepath.Rel(filepath.Dir(manifest), path)
			if err != nil {
				t.Fatal("invalid corpus path")
			}
		}
		wav, e := root.Open(path)
		if e != nil {
			t.Fatalf("cannot open WAV for example %d", count)
		}
		defer wav.Close()
		b, e := bounded(wav, maxInput)
		if e != nil || !validWAV(b, true) {
			t.Fatalf("expected 16 kHz PCM16 mono for example %d", count)
		}
		for off := 12; off+8 <= len(b); {
			size := int(binary.LittleEndian.Uint32(b[off+4:]))
			if string(b[off:off+4]) == "data" {
				return b[off+8 : off+8+size]
			}
			off += 8 + size + size%2
		}
		t.Fatal("no PCM data")
		return nil
	}
	var question []byte
	if path := os.Getenv("YAGPT_WAKE_QUESTION"); path != "" {
		question = load(path)
	}
	stats := map[string]map[string]int{}
	play := func(label string, pcm []byte, ring bool) {
		t.Helper()
		if err := os.WriteFile(command, nil, 0600); err != nil {
			t.Fatal(err)
		}
		// 16 kHz mono -> 48 kHz, six identical channels. End on a complete block.
		pdm := make([]byte, ((len(pcm)+319)/320)*wakeBlockIn*6*2)
		for i := 0; i < len(pcm); i += 2 {
			for j := range 18 {
				copy(pdm[i*18+j*2:], pcm[i:i+2])
			}
		}
		feed := io.MultiReader(wakePDMFixture(-40), bytes.NewReader(pdm), wakePDMFixture(-70, 35, -60))
		input := wakeInput{local: net, ringing: ring, allowed: func() bool { return true }, stopCapture: func() {}}
		req, e := c.readWake(t.Context(), feed, input)
		if e != nil && e.Error() != "wake capture stopped" {
			t.Fatalf("failed capture at example %d", count)
		}
		if net.Result().Class != -1 || (len(req.wav) > 0 && !validWAV(req.wav, true)) {
			t.Fatal("invalid capture state")
		}
		b, e := os.ReadFile(command)
		if e != nil {
			t.Fatal(e)
		}
		result := strings.TrimSpace(string(b))
		if req.kind != "" {
			if ring || result != "" {
				t.Fatal("provider request during a ring or timer command")
			}
			result = req.kind + "-direct"
			if req.follow {
				result = req.kind + "-follow"
			}
		}
		clear(req.wav)
		if result == "" {
			result = "none"
		}
		if stats[label] == nil {
			stats[label] = map[string]int{}
		}
		stats[label][result]++
	}
	dec := json.NewDecoder(f)
	for {
		var sample struct{ Kind, Path string }
		e := dec.Decode(&sample)
		if e == io.EOF {
			break
		}
		count++
		if e != nil {
			t.Fatalf("invalid manifest record %d", count)
		}
		switch sample.Kind {
		case "pos_gemini", "pos_gpt", "pos_stop", "pos_snooze", "pos_resume", "neg_prefix", "neg_word", "neg_sent":
		default:
			t.Fatalf("unrecognized category at record %d", count)
		}
		x := load(sample.Path)
		play("idle/"+sample.Kind, x, false)
		play("ring/"+sample.Kind, x, true)
		if len(question) > 0 && (sample.Kind == "pos_gemini" || sample.Kind == "pos_gpt") {
			for len(x) > 2 {
				v := int16(binary.LittleEndian.Uint16(x[len(x)-2:]))
				if v > 200 || v < -200 {
					break
				}
				x = x[:len(x)-2]
			}
			joined := append(append(bytes.Clone(x), make([]byte, 1600)...), question...) // 50 ms gap
			play("joined/"+sample.Kind, joined, false)
		}
	}
	if count == 0 {
		t.Fatal("empty corpus")
	}
	b, e := json.Marshal(stats)
	if e != nil {
		t.Fatal(e)
	}
	t.Logf("examples=%d results=%s", count, b)
}
