package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeviceSettingsIsolation(t *testing.T) {
	s := testCore(t)
	path := filepath.Join(t.TempDir(), "device.json")
	token := strings.Repeat("b", 64)
	s.device = &deviceGateway{cfg: deviceConfig{ID: "mini2", Token: token, Provider: "mock", Timezone: "UTC"}, configPath: path}
	if e := atomicDeviceConfig(path, s.device.cfg); e != nil {
		t.Fatal(e)
	}
	w := call(s, "PUT", "/v1/device/settings", `{"provider":"mock","model":"mock","timezone":"Europe/Moscow"}`, true)
	if w.Code != 200 || strings.Contains(w.Body.String(), token) {
		t.Fatal(w.Code, w.Body.String())
	}
	var cfg deviceConfig
	b, _ := os.ReadFile(path)
	if json.Unmarshal(b, &cfg) != nil || cfg.Token != token || cfg.Timezone != "Europe/Moscow" || cfg.ID != "mini2" {
		t.Fatal("persistence invalid")
	}
	if s.device.snapshot().Timezone != "Europe/Moscow" {
		t.Fatal("not applied")
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0600 {
		t.Fatal("secret file permissions")
	}
	for _, body := range []string{`{"provider":"mock","timezone":"Local"}`, `{"provider":"other","timezone":"UTC"}`, `{"provider":"mock","timezone":"UTC","token":"oops"}`} {
		if w = call(s, "PUT", "/v1/device/settings", body, true); w.Code != 400 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	r := httptest.NewRequest("GET", "/v1/device/settings", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	w = httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("device gained settings permission")
	}
}
