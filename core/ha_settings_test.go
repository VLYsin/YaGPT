package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestHASettingsLifecycle(t *testing.T) {
	dir := t.TempDir()
	m := http.NewServeMux()
	(&core{token: "demo"}).registerHARoutes(m, newHA(dir))
	path := "/v1/ha/settings"
	test := func(method, path, body string, status int, contains string) {
		t.Helper()
		w := haReq(m, method, path, body, true)
		if w.Code != status || !strings.Contains(w.Body.String(), contains) || strings.Contains(w.Body.String(), "SYNTH_SECRET") {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
	}
	if w := haReq(m, "PUT", path, "{}", false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	test("GET", path, "", 200, "not_configured")
	test("PUT", path, `{"url":"http://192.168.1.3","token":"SYNTH_SECRET"}`, 400, "invalid_ha_settings")
	test("PUT", path, `{"url":"http://192.168.1.3","allow_private_http":true,"token":"SYNTH_SECRET","entities":{"light.one":["turn_on"],"light.two":["turn_off"]},"aliases":{"light.one":"Лампа","light.two":"лампа"}}`, 200, `"token_configured":true`)
	h := newHA(dir)
	name := h.cfg.TokenFile
	info, e := os.Stat(filepath.Join(h.secrets, name))
	if e != nil || info.Mode().Perm() != 0600 {
		t.Fatal("token permissions")
	}
	if token, _ := h.token(); token != "SYNTH_SECRET" {
		t.Fatal("not persisted")
	}
	test("POST", "/v1/ha/resolve", `{"name":" ЛАМПА ","action":"turn_on"}`, 409, "ambiguous")
	test("PUT", path, `{"entities":{"light.one":["turn_on"]}}`, 200, "configured")
	test("POST", "/v1/ha/resolve", `{"name":" ЛАМПА ","action":"turn_on"}`, 200, `"preview":true`)
	test("POST", "/v1/ha/resolve", `{"name":"лампа","action":"turn_off"}`, 403, "not_allowed")
	test("PUT", path, `{"url":"https://other.invalid"}`, 400, "new_token_required")
	test("PUT", path, `{"token":"SYNTH_SECRET_2"}`, 200, "configured")
	if _, e := os.Stat(filepath.Join(h.secrets, name)); !os.IsNotExist(e) {
		t.Fatal("stale key")
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 3; j++ {
				if w := haReq(m, "PUT", path, `{"aliases":{"light.one":"Лампа"}}`, true); w.Code != 200 {
					t.Error(w.Code)
				}
				if w := haReq(m, "GET", "/v1/ha/status", "", true); w.Code != 200 {
					t.Error(w.Code)
				}
			}
		}()
	}
	wg.Wait()
	test("DELETE", path, "", 204, "")
	test("GET", "/v1/ha/status", "", 200, "not_configured")
	files, _ := os.ReadDir(h.secrets)
	if len(files) != 0 {
		t.Fatal("unexpected secret remaining")
	}
}
