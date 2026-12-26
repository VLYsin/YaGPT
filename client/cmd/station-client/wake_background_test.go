package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The three-second recognizer cap is not a break in ongoing speech.
// A second positive response must only be possible after a real pause.
func TestWakeRejectContinuousBackground(t *testing.T) {
	for _, tc := range []struct {
		name   string
		blocks []int
	}{
		{"continuous", []int{730, -30}},
		{"short-break", []int{400, -29, 180, -30}},
		{"break-straddles-cutoff", []int{282, -30}},
		{"short-break-straddles-cutoff", []int{282, -29, 120, -30}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checks := 0
			c := client{base: "https://fixture.invalid", http: &http.Client{Transport: streamTestRT(func(r *http.Request) (*http.Response, error) {
				checks++
				answer := `{"kind":""}`
				if checks == 2 {
					// Only the next, short utterance is a genuine call.
					if r.ContentLength != 44+2*wakeBlockOut*(wakePreRoll+44+wakeSilence) {
						t.Errorf("sent a continuation of rejected speech: %d bytes", r.ContentLength)
					}
					answer = `{"kind":"gpt","has_question":true}`
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(answer))}, nil
			})}}
			src := wakeInput{allowed: func() bool { return true }, stopCapture: func() {}}
			feed := wakePDMFixture(append(tc.blocks, -30, 44, -30)...)
			req, err := c.readWake(t.Context(), feed, src)
			if err != nil || checks != 2 || req.kind != "gpt" || req.follow || len(req.wav) != 44+2*wakeBlockOut*(wakePreRoll+44+wakeSilence) {
				t.Fatalf("checks=%d kind=%q bytes=%d error=%v", checks, req.kind, len(req.wav), err)
			}
		})
	}
}

func TestWakeShortTimerKeywords(t *testing.T) {
	for _, tc := range []struct {
		name, match string
		ringing     bool
		blocks      []int
		want        string
	}{
		{"pause", `{"kind":"snooze","score":0.8}`, false, []int{-42, 130, -30}, "pause"},
		{"long-pause", `{"kind":"snooze","score":0.8}`, false, []int{-42, 131, -30}, ""},
		{"resume", `{"kind":"resume","score":0.9}`, false, []int{90, -30}, "resume"},
		{"long-resume", `{"kind":"resume","score":0.9}`, false, []int{80, -20, 31, -30}, ""},
		{"verified-command", `{"kind":"snooze","text":"пауза"}`, false, []int{151, -30}, "pause"},
		// During a ring the VAD can also hear the alarm's own output.
		{"ring-not-starved", `{"kind":"stop","score":0.9}`, true, []int{300}, "stop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cache := alarmCache{Alarms: []scheduledAlarm{
				{ID: "running", Kind: "timer", DueAt: "2030-01-01T04:06:06Z"},
				{ID: "paused", Kind: "timer", DueAt: "2030-01-01T04:07:06Z", Paused: true},
			}}
			if err := saveCache(filepath.Join(dir, "alarms-cache.json"), cache); err != nil {
				t.Fatal(err)
			}
			checks := 0
			c := client{cfg: config{StateDir: dir}, base: "https://fixture.invalid", http: &http.Client{Transport: streamTestRT(func(r *http.Request) (*http.Response, error) {
				checks++
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.match))}, nil
			})}}
			src := wakeInput{allowed: func() bool { return true }, ringing: tc.ringing, stopCapture: func() {}}
			req, err := c.readWake(t.Context(), wakePDMFixture(tc.blocks...), src)
			if checks != 1 || req.kind != "" || len(req.wav) > 0 || (err != nil && err.Error() != "wake capture stopped") {
				t.Fatalf("checks=%d kind=%q error=%v", checks, req.kind, err)
			}
			cmd, err := os.ReadFile(filepath.Join(dir, "alarm-command"))
			if (err != nil && !os.IsNotExist(err)) || strings.TrimSpace(string(cmd)) != tc.want {
				t.Fatalf("command=%q want=%q err=%v", cmd, tc.want, err)
			}
		})
	}
}
