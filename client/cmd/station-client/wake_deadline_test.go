package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
)

func TestWakeQuestionDeadline(t *testing.T) {
	for _, tc := range []struct {
		name    string
		blocks  int
		allowed bool
		want    bool
	}{
		{"question", 48, true, true},
		{"noise", 8, true, false},
		{"silence", -30, true, false},
		{"mute", 48, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := client{base: "https://fixture.invalid", http: &http.Client{Transport: streamTestRT(func(r *http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"kind":"gpt"}`))}, nil
				})}}
				pipe, end := io.Pipe()
				defer pipe.Close()
				allowed := true
				src := wakeInput{allowed: func() bool { return true }, confirm: func() bool { return allowed },
					stopCapture: func() { allowed = tc.allowed; _ = end.Close() }}
				input := io.MultiReader(wakePDMFixture(30, -30, tc.blocks), pipe)
				req, err := c.readWake(context.Background(), input, src)
				if err != nil || (req.kind == "gpt" && req.follow && validWAV(req.wav, true)) != tc.want || !tc.want && len(req.wav) > 0 {
					t.Fatalf("kind=%q follow=%v bytes=%d error=%v", req.kind, req.follow, len(req.wav), err)
				}
			})
		})
	}
}

func TestWakeMuteAtHandoff(t *testing.T) {
	var c client // Any network request would fail this test.
	src := wakeInput{allowed: func() bool { return true }, confirm: func() bool { return false }}
	req, err := c.readWake(context.Background(), wakePDMFixture(40, -30), src)
	if err != nil || len(req.wav) != 0 {
		t.Fatal("forwarded muted microphone")
	}
}
