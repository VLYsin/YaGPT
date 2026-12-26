package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestWakeModeSentToCore(t *testing.T) {
	for _, mode := range []string{"idle", "ring"} {
		t.Run(mode, func(t *testing.T) {
			n := 0
			c := client{base: "https://fixture.invalid", http: &http.Client{Transport: streamTestRT(func(r *http.Request) (*http.Response, error) {
				n++
				if r.URL.Path != "/wake-check" || r.URL.Query().Get("mode") != mode {
					t.Errorf("mode not sent: %s", r.URL.RequestURI())
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"kind":""}`))}, nil
			})}}
			src := wakeInput{allowed: func() bool { return true }, ringing: mode == "ring", stopCapture: func() {}}
			req, err := c.readWake(t.Context(), wakePDMFixture(-40, 55, -35), src)
			if n != 1 || req.kind != "" || err == nil || err.Error() != "wake capture stopped" {
				t.Fatalf("checks=%d kind=%q err=%v", n, req.kind, err)
			}
		})
	}
}

func TestWakeBareTimerCommandBoundaries(t *testing.T) {
	var seg wakeSegment
	var block [wakeBlockOut]int16
	for _, tc := range []struct {
		before, gap, after int
		want               bool
	}{
		{20, 5, 20, false}, {55, 8, 42, false}, {20, 4, 20, true}, {19, 5, 20, true}, {20, 5, 19, true}, {42, 0, 50, true},
	} {
		seg.reset()
		for i, n := range []int{30, tc.before, tc.gap, tc.after, 30} {
			for range n {
				seg.add(block[:], i%2 == 1, false)
			}
		}
		if seg.shortCommand() != tc.want {
			t.Errorf("%+v: got %v", tc, seg.shortCommand())
		}
	}
}

func TestWakeSubframeWordBreak(t *testing.T) {
	for _, tc := range []struct {
		first int
		split bool
	}{{79, false}, {80, true}, {81, true}} {
		var seg wakeSegment
		var a, b, quiet [wakeBlockOut]int16
		for i := range a {
			if i < 80 {
				a[i] = -300
			}
			if i >= tc.first {
				b[i] = 300
			}
		}
		for range 20 {
			seg.add(a[:], true, false)
		}
		for range 4 {
			seg.add(quiet[:], false, false)
		}
		for range 20 {
			seg.add(b[:], true, false)
		}
		if seg.shortCommand() == tc.split {
			t.Fatalf("first sample=%d: split=%t", tc.first, tc.split)
		}
	}
}
