package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func haFixture(t *testing.T, server string, configure func(*haConfig)) (*haIntegration, string) {
	t.Helper()
	dir := t.TempDir()
	if e := os.Mkdir(filepath.Join(dir, "secrets"), 0700); e != nil {
		t.Fatal(e)
	}
	c := haConfig{URL: server, TokenFile: "ha.token", AllowPrivateHTTP: true, Entities: map[string][]string{"light.test": {"turn_on"}, "sensor.test": {}}}
	if configure != nil {
		configure(&c)
	}
	raw, _ := json.Marshal(c)
	if e := os.WriteFile(filepath.Join(dir, "homeassistant.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, "secrets", "ha.token"), []byte("synthetic-not-an-account"), 0600); e != nil {
		t.Fatal(e)
	}
	return newHA(dir), dir
}
func haReq(m http.Handler, method, path, body string, auth bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if auth {
		r.Header.Set("Authorization", "Bearer demo")
	}
	w := httptest.NewRecorder()
	m.ServeHTTP(w, r)
	return w
}
func TestHAHTTP(t *testing.T) {
	hits := 0
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.Header.Get("Authorization") != "Bearer synthetic-not-an-account" {
			t.Error("wrong credentials")
		}
		switch r.URL.Path {
		case "/api/":
			w.Write([]byte(`{"message":"API running."}`))
		case "/api/states/light.test":
			w.Write([]byte(`{"entity_id":"light.test","state":"off","attributes":{"friendly_name":"Лампа","private_note":"MUST_NOT_LEAK"}}`))
		case "/api/states/sensor.test":
			http.NotFound(w, r)
		case "/api/services/light/turn_on":
			var v map[string]string
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&v) != nil || len(v) != 1 || v["entity_id"] != "light.test" {
				t.Error("wrong service request")
			}
			w.Write([]byte(`[{"entity_id":"unrelated","secret":"MUST_NOT_LEAK"}]`))
		default:
			t.Error("unexpected request", r.URL.Path)
		}
	}))
	defer up.Close()
	h, _ := haFixture(t, up.URL, nil)
	m := http.NewServeMux()
	(&core{token: "demo"}).registerHARoutes(m, h)
	for _, tc := range []struct {
		method, path, body string
		auth               bool
		status             int
		want               string
	}{
		{"GET", "/v1/ha/status", "", false, 401, "unauthorized"}, {"GET", "/v1/ha/status", "", true, 200, "configured"},
		{"POST", "/v1/ha/action", `{"entity_id":"light.test","action":"turn_off"}`, true, 403, "not_allowed"},
		{"POST", "/v1/ha/action", `{"entity_id":"light.other","action":"turn_on"}`, true, 403, "not_allowed"},
		{"POST", "/v1/ha/action", `{"entity_id":"light.test","action":"turn_on","target":"all"}`, true, 400, "invalid_json"},
		{"POST", "/v1/ha/check", "", true, 200, "connected"}, {"GET", "/v1/ha/entities", "", true, 200, "Лампа"},
		{"POST", "/v1/ha/action", `{"entity_id":"light.test","action":"turn_on"}`, true, 200, "accepted"},
	} {
		w := haReq(m, tc.method, tc.path, tc.body, tc.auth)
		s := w.Body.String()
		if w.Code != tc.status || !strings.Contains(s, tc.want) || strings.Contains(s, "MUST_NOT_LEAK") || strings.Contains(s, "synthetic-not-an-account") {
			t.Errorf("%s %d %s", tc.path, w.Code, s)
		}
	}
	if hits != 4 {
		t.Fatalf("expected 4 upstream hits, got %d", hits)
	}
}
func TestHAConfigAndSecret(t *testing.T) {
	if n := newHA(t.TempDir()); n.status != "not_configured" {
		t.Fatal(n.status)
	}
	for _, change := range []func(*haConfig){func(c *haConfig) { c.URL = "http://example.org" }, func(c *haConfig) { c.TokenFile = "../api-token" }, func(c *haConfig) { c.Entities["light.test"] = []string{"restart"} }, func(c *haConfig) { c.URL = "https://user:password@example.org" }} {
		h, _ := haFixture(t, "https://ha.example.org", change)
		if h.status != "invalid_config" {
			t.Fatal("invalid configuration accepted")
		}
	}
	h, dir := haFixture(t, "https://ha.example.org", nil)
	if h.status != "configured" {
		t.Fatal(h.status)
	}
	key := filepath.Join(dir, "secrets", "ha.token")
	os.Chmod(key, 0644)
	if _, p := h.ready(); p == nil {
		t.Fatal("public key file read")
	}
	os.Rename(key, key+".save")
	os.Chmod(key+".save", 0600)
	os.Symlink(key+".save", key)
	if _, p := h.ready(); p == nil {
		t.Fatal("symlink accepted")
	}
}
func TestHARedirectAndUpstreamError(t *testing.T) {
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("redirect followed") }))
	defer destination.Close()
	from := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, destination.URL, 302) }))
	defer from.Close()
	h, _ := haFixture(t, from.URL, nil)
	m := http.NewServeMux()
	(&core{token: "demo"}).registerHARoutes(m, h)
	if w := haReq(m, "POST", "/v1/ha/check", "", true); w.Code != 502 || strings.Contains(w.Body.String(), destination.URL) {
		t.Fatal(w.Code)
	}
}
