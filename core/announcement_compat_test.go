package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLegacyStationCannotPlayOverrideAtFullVolume(t *testing.T) {
	s := announcementCore(t)
	admin := s.handler()
	device := s.device.handler(s, admin)
	send := func(route, body string, want int) {
		t.Helper()
		w := call(s, "POST", route, body, true)
		if w.Code != want || want == 409 && !strings.Contains(w.Body.String(), "say_volume_unsupported") {
			t.Fatalf("%s: got %d, want %d", route, w.Code, want)
		}
	}
	poll := func(suffix string, wantOverride bool) {
		t.Helper()
		r := httptest.NewRequest("GET", "/device/v1/jobs"+suffix, nil)
		r.Header.Set("X-Device-ID", s.device.cfg.ID)
		r.Header.Set("Authorization", "Bearer "+s.device.cfg.Token)
		w := httptest.NewRecorder()
		device.ServeHTTP(w, r)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "standard") || strings.Contains(w.Body.String(), "muted") != wantOverride {
			t.Fatalf("incorrect jobs for %s: %d", suffix, w.Code)
		}
	}
	version := func(v string) {
		s.device.telemetryStore.sample.Store(&deviceTelemetry{Version: v, LastChecked: time.Now()})
	}
	version("0.9.0")
	send("/v1/announce", `{"text":"muted","volume":0}`, 200)
	for _, v := range []string{"0.8.5", "0.8.99", "0.7.0"} {
		version(v)
		send("/v1/announce", `{"text":"quiet","volume":1}`, 409)
		send("/v1/device/jobs", `{"operation":"say","text":"quiet","value":0}`, 409)
	}
	send("/v1/announce", `{"text":"standard"}`, 200)
	poll("", false)
	poll("?wait_ms=1", false)
	for _, v := range []string{"0.9.0", "0.10.0", "1.0.0"} {
		version(v)
		poll("", true)
		poll("?wait_ms=1", true)
	}
	if len(s.jobQueue.rows) != 2 {
		t.Fatal("unexpected queued jobs")
	}
}
