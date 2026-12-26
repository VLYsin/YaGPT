package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"yagpt-client/internal/spotter"
)

func TestWakePreRollAndBounds(t *testing.T) {
	var s wakeSegment
	var block [wakeBlockOut]int16
	for i := range 80 {
		block[0] = int16(i)
		if p, done := s.add(block[:], false, false); done || p != nil {
			t.Fatal("silence started an utterance")
		}
	}
	block[0] = 100
	p, done := s.add(block[:], true, false)
	if done || len(p) != 31*wakeBlockOut || p[0] != 50 || p[wakeBlockOut*29] != 79 || p[30*wakeBlockOut] != 100 {
		t.Fatal("invalid pre-roll")
	}
	for i := range wakeSilence {
		p, done = s.add(block[:], false, false)
		if len(p) != wakeBlockOut || done != (i == wakeSilence-1) {
			t.Fatalf("incorrect trailing silence at %d", i)
		}
	}
	for _, question := range []bool{false, true} {
		s.reset()
		limit := wakeMaxUtt
		if question {
			limit = wakeMaxFu
		}
		for i := 0; i < limit; i += wakeBlockOut {
			p, done = s.add(block[:], true, question)
			if len(p) != wakeBlockOut || done != (i+wakeBlockOut == limit) {
				t.Fatal("unbounded VAD or stale pre-roll")
			}
		}
	}
}

// Positive block counts simulate speech, negative counts silence. No device I/O.
func wakePDMFixture(runs ...int) io.Reader {
	var readers []io.Reader
	for _, n := range runs {
		v := int16(700)
		if n < 0 {
			v = 0
			n = -n
		}
		b := make([]byte, n*6*2*wakeBlockIn)
		for i := 0; i < len(b); i += 2 {
			binary.LittleEndian.PutUint16(b[i:], uint16(v))
		}
		readers = append(readers, bytes.NewReader(b))
	}
	return io.MultiReader(readers...)
}

func TestWakeCaptureRouting(t *testing.T) {
	for _, tc := range []struct {
		kind, text        string
		ringing           bool
		blocks            []int
		wantKind, command string
		follow            bool
	}{
		{"gemini", "", false, []int{-35, 40, -30, -24, 24, -45}, "gemini", "", true},
		{"gpt", "джи пи ти привет", false, []int{-30, 70, -30}, "gpt", "", false},
		{"gemini", "", true, []int{-30, 95, -30}, "", "", false},
		{"snooze", "", true, []int{34, -30}, "", "snooze", false},
		{"stop", "", true, []int{25, -30}, "", "stop", false},
		{"stop", "", false, []int{25, -30}, "", "", false},
		{"untrusted", "", false, []int{200, -30}, "", "", false},
	} {
		t.Run(fmt.Sprintf("%s-ring-%v", tc.kind, tc.ringing), func(t *testing.T) {
			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				if r.URL.Path != "/wake-check" || !validWAV(b, true) {
					t.Error("wrong route or VAD audio")
				}
				requests.Add(1)
				_ = json.NewEncoder(w).Encode(map[string]string{"kind": tc.kind, "text": tc.text})
			}))
			defer srv.Close()
			dir := t.TempDir()
			c := client{base: srv.URL, http: srv.Client(), cfg: config{StateDir: dir}}
			src := wakeInput{allowed: func() bool { return true }, ringing: tc.ringing, stopCapture: func() {}}
			req, err := c.readWake(context.Background(), wakePDMFixture(tc.blocks...), src)
			// An ignored match continues to read until EOF instead of starting a turn.
			if (tc.wantKind != "" || tc.command != "") && err != nil {
				t.Fatal(err)
			}
			if requests.Load() != 1 || req.kind != tc.wantKind || req.follow != tc.follow {
				t.Fatalf("requests=%d kind=%q follow=%v", requests.Load(), req.kind, req.follow)
			}
			if req.kind != "" && !validWAV(req.wav, true) {
				t.Fatal("missing question")
			}
			if tc.follow && len(req.wav) != 44+2*wakeBlockOut*(24+24+45) {
				t.Fatal("wake word leaked into separate question")
			}
			buf, _ := os.ReadFile(filepath.Join(dir, "alarm-command"))
			if strings.TrimSpace(string(buf)) != tc.command {
				t.Fatalf("unexpected command: %s", buf)
			}
		})
	}
}

func TestWakePrivacyGate(t *testing.T) {
	c := client{cfg: config{StateDir: t.TempDir()}} // no HTTP client: use of network would fail the test
	local, err := spotter.Load("../../../core/scripts/wake-custom/model.tflite")
	if err != nil {
		t.Fatal(err)
	}
	source := wakeInput{local: local, allowed: func() bool { return true }, stopCapture: func() {}}
	req, _ := c.readWake(context.Background(), wakePDMFixture(-35, 80, -30), source)
	if req.kind != "" || len(req.wav) != 0 {
		t.Fatal("constant signal activated local spotter")
	}
	if local.Result().Class != -1 {
		t.Fatal("state not cleared on exit")
	}
	source.local = nil
	source.allowed = func() bool { return false }
	req, err = c.readWake(context.Background(), wakePDMFixture(120, -30), source)
	if err != nil || len(req.wav) != 0 {
		t.Fatal("capture not released on loss of focus")
	}
	c.cfg.LocalWakeModel = filepath.Join(c.cfg.StateDir, "missing")
	wakeServerLoop(context.Background(), &c)
}

func TestWakeFollowupBackgroundAndStop(t *testing.T) {
	for _, tc := range []struct {
		text string
		ok   bool
	}{
		{"да", true}, {"как дела", true}, {"Музыка", false}, {"стоп!", false}, {"Отмена", false}, {"", false}, {"Субтитры", false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/speech-check" {
				t.Errorf("unexpected request %s", r.URL.Path)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"text": tc.text})
		}))
		c := client{base: srv.URL, http: srv.Client()}
		got := wakeFollowSpeechOK(context.Background(), &c, wavFromPCM16k(make([]int16, 3200)))
		srv.Close()
		if got != tc.ok {
			t.Fatalf("%q: got %v", tc.text, got)
		}
	}
}

func TestWakeTimerCommandSelectsEligibleTimer(t *testing.T) {
	dir := t.TempDir()
	for _, verb := range []string{"snooze", "stop", "resume", "cancel"} {
		if wakeCommand(dir, verb, false) != "" {
			t.Fatal("command issued without timer")
		}
	}
	cache := alarmCache{Alarms: []scheduledAlarm{
		{ID: "future", Kind: "alarm", DueAt: "2030-01-01T04:05:06Z"},
		{ID: "running", Kind: "timer", DueAt: "2030-01-01T04:06:06Z"},
		{ID: "paused", Kind: "timer", DueAt: "2030-01-01T04:07:06Z", Paused: true},
	}}
	if err := saveCache(filepath.Join(dir, "alarms-cache.json"), cache); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ word, cmd, id string }{{"snooze", "pause", "running"}, {"resume", "resume", "paused"}} {
		cmd := wakeCommand(dir, tc.word, false)
		got, ok := timerTarget(cache, cmd)
		if cmd != tc.cmd || !ok || got.ID != tc.id {
			t.Fatalf("got %q => %+v", cmd, got)
		}
	}
	if wakeCommand(dir, "stop", false) != "" {
		t.Fatal("plain stop deleted countdown")
	}
}
