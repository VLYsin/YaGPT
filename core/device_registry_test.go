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

func TestExtraDeviceRegistry(t *testing.T) {
	p := filepath.Join(t.TempDir(), "registry.json")
	s := &core{token: strings.Repeat("a", 64), device: &deviceGateway{cfg: deviceConfig{ID: "first", Token: strings.Repeat("b", 64)}}}
	reg, e := openDeviceRegistry(p, s)
	if e != nil {
		t.Fatal(e)
	}
	adm := http.NewServeMux()
	reg.registerAdmin(adm)
	req := func(h http.Handler, m, path, id, key, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(m, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("X-Device-ID", id)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	key := strings.Repeat("c", 64)
	key2 := strings.Repeat("d", 64)
	enroll := func(id, k string) int {
		b, _ := json.Marshal(map[string]string{"id": id, "token_sha256": tokenDigest(k)})
		w := req(adm, "POST", "/v1/device-registry", "", s.token, string(b))
		if strings.Contains(w.Body.String(), tokenDigest(k)) || strings.Contains(w.Body.String(), k) {
			t.Fatal("credential echoed")
		}
		return w.Code
	}
	for _, tc := range []struct {
		id, k string
		want  int
	}{{"admin", key, 409}, {"FIRST", key, 409}, {"other", s.token, 409}, {"other", s.device.snapshot().Token, 409}, {"second", key, 201}, {"second", key2, 409}, {"third", key, 409}, {"third", key2, 201}} {
		if c := enroll(tc.id, tc.k); c != tc.want {
			t.Fatal(tc.id, c, tc.want)
		}
	}
	b, e := os.ReadFile(p)
	if e != nil || strings.Contains(string(b), key) || strings.Contains(string(b), key2) {
		t.Fatal("unexpected disk contents")
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0600 {
		t.Fatal(st.Mode())
	}
	reg, e = openDeviceRegistry(p, s)
	if e != nil {
		t.Fatal(e)
	}
	adm = http.NewServeMux()
	reg.registerAdmin(adm)
	device := reg.handler(s.device.handler(s, http.NotFoundHandler()))
	for _, tt := range []struct {
		path, id, k string
		want        int
	}{{"/device/v1/heartbeat", "second", key, 200}, {"/device/v1/heartbeat", "third", key, 401}, {"/device/v1/heartbeat", "first", key, 401}, {"/device/v1/heartbeat", "second", s.device.snapshot().Token, 401}, {"/device/v1/heartbeat", "first", s.device.snapshot().Token, 200}, {"/device/v1/alarms", "second", key, 404}, {"/v1/device-registry", "second", key, 404}, {"/device/v1/turn", "third", key2, 404}} {
		if w := req(device, "GET", tt.path, tt.id, tt.k, ""); w.Code != tt.want {
			t.Fatal(tt.id, tt.path, w.Code, tt.want)
		}
	}
	if w := req(adm, "GET", "/v1/device-registry", "", key, ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := req(adm, "GET", "/v1/device-registry", "", s.token, ""); w.Code != 200 || strings.Contains(w.Body.String(), tokenDigest(key)) {
		t.Fatal("registry listing")
	}
	if w := req(adm, "DELETE", "/v1/device-registry/second", "", s.token, ""); w.Code != 204 {
		t.Fatal(w.Code)
	}
	reg, e = openDeviceRegistry(p, s)
	if e != nil {
		t.Fatal(e)
	}
	device = reg.handler(nil)
	adm = http.NewServeMux()
	reg.registerAdmin(adm)
	if c := req(device, "GET", "/device/v1/heartbeat", "second", key, "").Code; c != 401 {
		t.Fatal("revocation not persistent", c)
	}
	if c := enroll("second", strings.Repeat("e", 64)); c != 409 {
		t.Fatal("tombstone dropped", c)
	}
	if c := enroll("new", key); c != 409 {
		t.Fatal("revoked credential reused", c)
	}
	if err := os.Chmod(p, 0644); err != nil {
		t.Fatal(err)
	}
	if _, e = openDeviceRegistry(p, s); e == nil {
		t.Fatal("insecure permissions accepted")
	}
}

func TestRegistryDirectorySyncFailure(t *testing.T) {
	s := &core{token: strings.Repeat("a", 64)}
	reg, e := openDeviceRegistry(filepath.Join(t.TempDir(), "registry"), s)
	if e != nil {
		t.Fatal(e)
	}
	key := strings.Repeat("c", 64)
	row := extraRecord{ID: "secondary", Digest: tokenDigest(key)}
	if e = reg.save([]extraRecord{row}); e != nil {
		t.Fatal(e)
	}
	reg.runtime[row.ID] = new(extraRuntime)
	mux := http.NewServeMux()
	reg.registerAdmin(mux)
	revoke := func() int {
		r := httptest.NewRequest("DELETE", "/v1/device-registry/secondary", nil)
		r.Header.Set("Authorization", "Bearer "+s.token)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	reg.syncParent = func(string) error { return os.ErrPermission }
	if code := revoke(); code != 503 || !reg.records[0].Revoked || !reg.dirtyRevocation {
		t.Fatal(code)
	}
	if code := revoke(); code != 503 {
		t.Fatal(code)
	}
	r := httptest.NewRequest("GET", "/device/v1/heartbeat", nil)
	r.Header.Set("Authorization", "Bearer "+key)
	r.Header.Set("X-Device-ID", row.ID)
	w := httptest.NewRecorder()
	reg.handler(nil).ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
	reg.syncParent = nil
	if code := revoke(); code != 204 || reg.dirtyRevocation {
		t.Fatal(code)
	}
	other, e := openDeviceRegistry(reg.path, s)
	if e != nil || !other.records[0].Revoked {
		t.Fatal(e)
	}
}
