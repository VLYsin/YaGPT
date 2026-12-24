package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Exercise both real route trees with valid credentials for the wrong listener.
// No external provider or station is involved.
func TestOpenAPIV010WrongListener(t *testing.T) {
	c := testCore(t)
	cfg := deviceConfig{ID: "test-station", Token: strings.Repeat("b", 64), Provider: "mock", Model: "mock"}
	c.device = &deviceGateway{cfg: cfg}
	admin := c.handler()
	station := c.device.handler(c, admin)
	for _, tc := range []struct {
		method, path string
		handler      http.Handler
		token        string
	}{
		{"POST", "/v1/voice/stream", station, cfg.Token},
		{"GET", "/v1/metrics/local", station, cfg.Token},
		{"GET", "/v1/persona", station, cfg.Token},
		{"POST", "/device/v1/turn-stream", admin, c.token},
		{"POST", "/v1/ha/read-state", station, cfg.Token},
		{"POST", "/device/v1/dialog-sessions", admin, c.token},
		{"DELETE", "/device/v1/dialog-sessions/" + strings.Repeat("c", 32), admin, c.token},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader("{}"))
		r.Header.Set("Authorization", "Bearer "+tc.token)
		r.Header.Set("X-Device-ID", cfg.ID)
		w := httptest.NewRecorder()
		tc.handler.ServeHTTP(w, r)
		if w.Code != 404 && w.Code != 405 {
			t.Errorf("%s %s on wrong listener: %d", tc.method, tc.path, w.Code)
		}
	}
}
