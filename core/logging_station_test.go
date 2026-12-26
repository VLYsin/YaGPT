package main

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestStationLogOverrideHeartbeat(t *testing.T) {
	s := wakeTestCore(t)
	oldLevel, oldStation := currentLogLevel.Load(), configuredStationLogLevel()
	t.Cleanup(func() {
		logSettingsMu.Lock()
		defer logSettingsMu.Unlock()
		currentLogLevel.Store(oldLevel)
		stationLogLevel = oldStation
	})
	t.Setenv("YAGPT_LOG_LEVEL", "info")
	initLogLevel()
	check := func(expected string) {
		t.Helper()
		r := httptest.NewRequest("GET", "/device/v1/heartbeat", nil)
		r.Header.Set("X-Device-ID", s.device.cfg.ID)
		r.Header.Set("Authorization", "Bearer "+s.device.cfg.Token)
		w := httptest.NewRecorder()
		s.device.handler(s, s.handler()).ServeHTTP(w, r)
		var h struct {
			Level *string `json:"log_level"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &h) != nil || h.Level == nil || *h.Level != expected {
			t.Fatalf("expected %q in heartbeat: %s", expected, w.Body.String())
		}
	}
	check("")
	for _, tc := range []struct {
		body, want string
		code       int
	}{
		{`{"level":"warn","station_level":"debug"}`, "debug", 200},
		{`{"level":"info"}`, "debug", 200},
		{`{"level":"warn","station_level":"bad"}`, "debug", 400},
		{`{"level":"debug","station_level":"warning"}`, "warn", 200},
		{`{"level":"error","station_level":""}`, "", 200},
	} {
		w := call(s, "PUT", "/v1/logging", tc.body, true)
		if w.Code != tc.code {
			t.Fatal(w.Code, w.Body.String())
		}
		check(tc.want)
		initLogLevel()
		check(tc.want)
	}
}
