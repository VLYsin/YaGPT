package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLightingStaged(t *testing.T) {
	c := testCore(t)
	d := &lightingStore{path: filepath.Join(t.TempDir(), "lighting.json")}
	m := http.NewServeMux()
	c.registerLighting(m, d)
	req := func(method, body, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/v1/lighting", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		return w
	}
	if w := req("GET", "", "wrong"); w.Code != 401 {
		t.Fatal(w.Code)
	}
	p := defaultLighting()
	p.Effect = "rainbow"
	b, _ := json.Marshal(p)
	if w := req("PUT", string(b), c.token); w.Code != 200 || !strings.Contains(w.Body.String(), `"applied":false`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if st, e := os.Stat(d.path); e != nil || st.Mode().Perm() != 0600 {
		t.Fatal(st, e)
	}
	v, e := (&lightingStore{path: d.path}).read()
	if e != nil || v.Effect != "rainbow" {
		t.Fatal(v, e)
	}
	p.Brightness = 101
	b, _ = json.Marshal(p)
	if w := req("PUT", string(b), c.token); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if v, e = d.read(); e != nil || v.Brightness != 50 {
		t.Fatal(v, e)
	}
}

func TestLightingRuntimeAcknowledgesOnlyMatchingRecentProfile(t *testing.T) {
	c := testCore(t)
	p := defaultLighting()
	if c.lightingRuntime(p) != "offline" {
		t.Fatal("missing device")
	}
	c.device = &deviceGateway{}
	c.device.lastSeen.Store(time.Now().UnixNano())
	if c.lightingRuntime(p) != "unconfirmed" {
		t.Fatal("missing report")
	}
	b, _ := json.Marshal(p)
	d := sha256.Sum256(b)
	digest := hex.EncodeToString(d[:])
	c.device.telemetryStore.sample.Store(&deviceTelemetry{LastChecked: time.Now(), LightingState: "standalone_applied", LightingDigest: digest})
	if c.lightingRuntime(p) != "standalone_applied" {
		t.Fatal("valid report rejected")
	}
	store := &lightingStore{path: filepath.Join(t.TempDir(), "lighting.json")}
	mux := http.NewServeMux()
	c.registerLighting(mux, store)
	request := func(method string, p lightingProfile) *httptest.ResponseRecorder {
		b, _ := json.Marshal(p)
		r := httptest.NewRequest(method, "/v1/lighting", strings.NewReader(string(b)))
		r.Header.Set("Authorization", "Bearer "+c.token)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := request("GET", p); w.Code != 200 || !strings.Contains(w.Body.String(), `"runtime":"standalone_applied"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	changed := p
	changed.Brightness = 13
	if w := request("PUT", changed); w.Code != 200 || !strings.Contains(w.Body.String(), `"runtime":"pending"`) {
		t.Fatal(w.Code, w.Body.String())
	}

	p.Brightness = 12
	if c.lightingRuntime(p) != "pending" {
		t.Fatal("stale digest verified")
	}
	if _, err := parseTelemetry([]byte(`{"client_version":"0.8.3","lighting_state":"standalone_applied"}`)); err == nil {
		t.Fatal("missing digest accepted")
	}
	if _, err := parseTelemetry([]byte(`{"client_version":"0.8.3","lighting_state":"standalone_applied","lighting_digest":"` + digest + `"}`)); err != nil {
		t.Fatal(err)
	}
}
