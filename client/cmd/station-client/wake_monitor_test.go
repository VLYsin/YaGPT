package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestWakeDiagnosticsNegotiation(t *testing.T) {
	var count int
	c := client{base: "https://fixture.invalid", cfg: config{ID: "mini", StateDir: t.TempDir()}}
	c.wake.listener("model_error")
	c.wake.event("recognizer_failed")
	c.http = &http.Client{Transport: streamTestRT(func(r *http.Request) (*http.Response, error) {
		var sample stationTelemetry
		if err := json.NewDecoder(r.Body).Decode(&sample); err != nil {
			t.Fatal(err)
		}
		count++
		switch count {
		case 1, 3:
			if sample.WakeListener != "" || sample.WakeEvent != "" {
				t.Fatal("unexpected telemetry for legacy Core")
			}
		case 2:
			if sample.WakeListener != "model_error" || sample.WakeEvent != "recognizer_failed" {
				t.Fatal("lost listener diagnostics")
			}
			return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"telemetry_invalid"}}`))}, nil
		}
		raw := fmt.Sprintf(`{"id":"mini","status":"ready","wake_diagnostics":%t}`, count == 1)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw))}, nil
	})}
	for i := 1; i <= 3; i++ {
		_, err := c.statusWithTelemetry(context.Background())
		if (err != nil) != (i == 2) {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	c.wake.enabled.Store(true)
	var expired stationTelemetry
	c.wake.report(&expired, time.Now().Add(5*time.Minute))
	if expired.WakeListener != "model_error" || expired.WakeEvent != "" {
		t.Fatal("stale event")
	}
}

func TestWakeNameWindow(t *testing.T) {
	for _, n := range []int{0, 7, 30, 40} {
		var s wakeSegment
		var x [wakeBlockOut]int16
		for range n {
			s.add(x[:], false, false)
		}
		for i := 1; i <= 121; i++ {
			s.add(x[:], true, false)
			if s.inNameWindow() != (i <= 120) {
				t.Fatalf("pre=%d block=%d", n, i)
			}
		}
	}
}

func TestWakeServerTimingOverridesDuration(t *testing.T) {
	for _, hasQuestion := range []bool{false, true} {
		c := client{base: "https://fixture.invalid", http: &http.Client{Transport: streamTestRT(func(r *http.Request) (*http.Response, error) {
			raw := fmt.Sprintf(`{"kind":"gemini","has_question":%t}`, hasQuestion)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw))}, nil
		})}}
		src := wakeInput{allowed: func() bool { return true }, stopCapture: func() {}}
		blocks := []int{-30, 95, -30, 45, -45}
		if hasQuestion {
			blocks = []int{-30, 60, -30}
		}
		req, err := c.readWake(context.Background(), wakePDMFixture(blocks...), src)
		if err != nil || req.kind != "gemini" || req.follow == hasQuestion {
			t.Fatalf("has_question=%v kind=%q follow=%v err=%v", hasQuestion, req.kind, req.follow, err)
		}
	}
}
