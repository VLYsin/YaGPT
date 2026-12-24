package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDeviceScope(t *testing.T) {
	s := testCore(t)
	d := &deviceGateway{cfg: deviceConfig{ID: "station", Token: strings.Repeat("b", 64), Provider: "mock", Timezone: "Europe/Moscow"}}
	s.device = d
	h := d.handler(s, s.handler())
	call := func(method, path, body, token, id string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Device-ID", id)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, tc := range []struct {
		method, path, body, token, id string
		status                        int
	}{
		{"GET", "/device/v1/heartbeat", "", d.cfg.Token, "station", 200},
		{"GET", "/device/v1/heartbeat", "", s.token, "station", 401},
		{"GET", "/device/v1/heartbeat", "", d.cfg.Token, "wrong", 401},
		{"GET", "/v1/providers", "", d.cfg.Token, "station", 404},
		{"POST", "/device/v1/ha/action", "{}", d.cfg.Token, "station", 404},
		{"DELETE", "/device/v1/alarms/test", "", d.cfg.Token, "station", 404},
		{"POST", "/device/v1/chat", `{"text":"hello","provider":"chatgpt"}`, d.cfg.Token, "station", 400},
		{"POST", "/device/v1/chat", `{"text":"hello"}`, d.cfg.Token, "station", 200},
		{"POST", "/device/v1/commands", `{"text":"который час","execute":false}`, d.cfg.Token, "station", 200},
		{"GET", "/device/v1/alarms", "", d.cfg.Token, "station", 200},
	} {
		w := call(tc.method, tc.path, tc.body, tc.token, tc.id)
		if w.Code != tc.status {
			t.Fatalf("%s %s: %d expected %d %s", tc.method, tc.path, w.Code, tc.status, w.Body.String())
		}
		if strings.Contains(w.Body.String(), s.token) || strings.Contains(w.Body.String(), d.cfg.Token) {
			t.Fatal("token exposed")
		}
	}
	if !d.online() {
		t.Fatal("heartbeat not recorded")
	}
	r := httptest.NewRequest("GET", "/v1/devices", nil)
	r.Header.Set("Authorization", "Bearer "+d.cfg.Token)
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("device token grants admin")
	}
}
