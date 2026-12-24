package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestComponentsAPI(t *testing.T) {
	old := dataDir
	dir := t.TempDir()
	dataDir = dir
	defer func() { dataDir = old }()
	s := testCore(t)

	w := call(s, "GET", "/v1/components", "", true)
	if w.Code != 200 {
		t.Fatalf("GET defaults: %d %s", w.Code, w.Body.String())
	}
	var got struct {
		Settings componentsSettings `json:"settings"`
		Secrets  map[string]bool    `json:"secrets"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Settings.AirPlay.Name != "YaGPT AirPlay" || got.Settings.Wake.Engine != "server_vosk" || got.Secrets["esphome_api_key_configured"] {
		t.Fatalf("unexpected defaults: %+v %+v", got.Settings, got.Secrets)
	}

	body := `{"airplay":{"enabled":true,"name":"Mini 2 AirPlay","listen_address":":7000","device":"default","output_delay_ms":160,"initial_volume_db":-20},` +
		`"bt_proxy":{"enabled":false,"aliases":"spotifyd=Spotify"},` +
		`"esphome":{"enabled":true,"name":"mini2","mac_address":"AA:BB:CC:DD:EE:FF","port":6053,"model":"Yandex Station Mini 2 (YA00020)"},` +
		`"sendspin":{"enabled":true,"server_addr":"192.0.2.10:8927","path":"/sendspin","name":"YaGPT Station","output":"-"},` +
		`"wake":{"engine":"local_tflite","wake_word":"сонет","model_path":"/data/opt/sonet/model.tflite","threshold":0.5}}`
	w = call(s, "PUT", "/v1/components", body, true)
	if w.Code != 200 {
		t.Fatalf("PUT components: %d %s", w.Code, w.Body.String())
	}
	st, err := os.Stat(filepath.Join(dir, "components.json"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("components.json perms: %v %v", st, err)
	}
	w = call(s, "GET", "/v1/components", "", true)
	if json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Settings.Wake.Engine != "local_tflite" || got.Settings.ESPHome.Name != "mini2" {
		t.Fatalf("GET after PUT: %s", w.Body.String())
	}

	for _, bad := range []string{
		`{"airplay":{"name":"ok","listen_address":"bad"}}`,
		`{"airplay":{"name":"` + strings.Repeat("x", 70) + `","listen_address":":7000"}}`,
		`{"wake":{"engine":"unknown"}}`,
		`{"sendspin":{"server_addr":"bad host"}}`,
		`{"airplay":{"name":"ok","listen_address":":7000"},"unknown":1}`,
	} {
		if w = call(s, "PUT", "/v1/components", bad, true); w.Code != 400 {
			t.Fatalf("expected 400 for %s, got %d %s", bad, w.Code, w.Body.String())
		}
	}

	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	if w = call(s, "PUT", "/v1/components/esphome/key", `{"api_key":"short"}`, true); w.Code != 400 {
		t.Fatalf("bad esphome key accepted: %d", w.Code)
	}
	w = call(s, "PUT", "/v1/components/esphome/key", `{"api_key":"`+key+`"}`, true)
	if w.Code != 200 || strings.Contains(w.Body.String(), key) {
		t.Fatalf("store esphome key: %d %s", w.Code, w.Body.String())
	}
	if st, err := os.Stat(filepath.Join(dir, "secrets", "esphome-api-key")); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("esphome key perms: %v %v", st, err)
	}
	psk := base64.RawStdEncoding.EncodeToString([]byte(strings.Repeat("p", 32)))
	if w = call(s, "PUT", "/v1/components/sendspin/psk", `{"psk":"`+psk+`"}`, true); w.Code != 200 || strings.Contains(w.Body.String(), psk) {
		t.Fatalf("store psk: %d %s", w.Code, w.Body.String())
	}
	w = call(s, "GET", "/v1/components", "", true)
	if json.Unmarshal(w.Body.Bytes(), &got) != nil || !got.Secrets["esphome_api_key_configured"] || !got.Secrets["sendspin_psk_configured"] {
		t.Fatalf("secrets status: %s", w.Body.String())
	}
	if w = call(s, "DELETE", "/v1/components/esphome/key", "", true); w.Code != 200 {
		t.Fatalf("delete esphome key: %d", w.Code)
	}
	if w = call(s, "DELETE", "/v1/components/sendspin/psk", "", true); w.Code != 200 {
		t.Fatalf("delete psk: %d", w.Code)
	}
	if _, err := os.Stat(filepath.Join(dir, "secrets", "esphome-api-key")); !os.IsNotExist(err) {
		t.Fatal("esphome key not removed")
	}
	r := httptest.NewRequest("GET", "/v1/components", nil)
	rr := httptest.NewRecorder()
	s.handler().ServeHTTP(rr, r)
	if rr.Code != 401 {
		t.Fatalf("unauthenticated GET: %d", rr.Code)
	}
}
