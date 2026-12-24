package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeVoice struct{}

func (fakeVoice) Exchange(context.Context, []byte) ([]byte, error) { return turnWAV(), nil }
func (fakeVoice) Ready(context.Context) bool                       { return true }
func testCore(t *testing.T) *core {
	t.Helper()
	a, e := loadAlarms(filepath.Join(t.TempDir(), "alarms.json"))
	if e != nil {
		t.Fatal(e)
	}
	return &core{persona: newPersonaStore(filepath.Join(t.TempDir(), "persona.json")), calendar: &calendarStore{path: filepath.Join(t.TempDir(), "calendar.json")}, providerSettingsPath: filepath.Join(t.TempDir(), "providers.json"), token: strings.Repeat("a", 64), busy: make(chan struct{}, 1), alarms: a, assets: "assets", voice: fakeVoice{}, chat: actualChat}
}
func call(c *core, method, path, body string, auth bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if auth {
		r.Header.Set("Authorization", "Bearer "+c.token)
	}
	w := httptest.NewRecorder()
	c.handler().ServeHTTP(w, r)
	return w
}
func TestAPI(t *testing.T) {
	c := testCore(t)
	cases := []struct {
		method, path, body string
		auth               bool
		status             int
	}{
		{"GET", "/healthz", "", false, 200}, {"GET", "/openapi.json", "", false, 200}, {"GET", "/swagger/", "", false, 200}, {"GET", "/v1/status", "", false, 401}, {"GET", "/v1/status", "", true, 200}, {"GET", "/v1/providers", "", true, 200}, {"POST", "/v1/chat", `{"provider":"mock","text":"привет"}`, true, 200}, {"POST", "/v1/chat", `{"text":"привет"}`, true, 400}, {"POST", "/v1/chat", `{"provider":"invalid","text":"hi"}`, true, 400}, {"POST", "/v1/chat", `{"provider":"chatgpt","text":"hi"}`, true, 409}, {"POST", "/v1/tts", `{"text":"привет"}`, true, 410}, {"POST", "/v1/tts", `{"text":""}`, true, 410}, {"POST", "/v1/stt", "bad", true, 410}, {"POST", "/v1/voice", "bad", true, 400}}
	for _, v := range cases {
		w := call(c, v.method, v.path, v.body, v.auth)
		if w.Code != v.status {
			t.Fatalf("%s %s: %d != %d %s", v.method, v.path, w.Code, v.status, w.Body.String())
		}
	}
	c.busy <- struct{}{}
	if w := call(c, "POST", "/v1/voice", "", true); w.Code != 429 {
		t.Fatal(w.Code)
	}
	<-c.busy
}
func TestAlarmsPersist(t *testing.T) {
	c := testCore(t)
	due := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	w := call(c, "POST", "/v1/alarms", `{"label":"test","due_at":"`+due+`"}`, true)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	var a alarm
	json.Unmarshal(w.Body.Bytes(), &a)
	next, e := loadAlarms(c.alarms.path)
	if e != nil || len(next.values) != 1 || next.values[0].ID != a.ID {
		t.Fatal("persistence failure")
	}
	c.alarms = next
	if w = call(c, "POST", "/v1/alarms/"+a.ID+"/ack", "", true); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w = call(c, "GET", "/v1/alarms?due=true", "", true); !bytes.Equal(bytes.TrimSpace(w.Body.Bytes()), []byte("[]")) {
		t.Fatal(w.Body.String())
	}
	a.DueAt = time.Now().Add(-time.Second)
	if e = next.save([]alarm{a}); e != nil {
		t.Fatal(e)
	}
	if w = call(c, "POST", "/v1/alarms/"+a.ID+"/ack", "", true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w = call(c, "DELETE", "/v1/alarms/"+a.ID, "", true); w.Code != 204 {
		t.Fatal(w.Code)
	}
}
func TestOpenAPIRoutes(t *testing.T) {
	b, e := os.ReadFile("assets/openapi.json")
	if e != nil {
		t.Fatal(e)
	}
	var d struct{ Paths map[string]map[string]any }
	if json.Unmarshal(b, &d) != nil {
		t.Fatal("invalid spec")
	}
	c := testCore(t)
	c.device = &deviceGateway{cfg: deviceConfig{ID: "test-station", Token: strings.Repeat("b", 64)}}
	c.registry, e = openDeviceRegistry(filepath.Join(t.TempDir(), "registry.json"), c)
	if e != nil {
		t.Fatal(e)
	}
	c.jobQueue = newDeviceJobQueue(filepath.Join(t.TempDir(), "jobs.json"))
	c.sessions.enabled = true
	job := strings.Repeat("e", 32)
	if !c.sessions.grantDialog(job, c.device.cfg.ID, time.Now().Add(10*time.Second)) {
		t.Fatal("dialog fixture grant")
	}
	dlg, err := c.sessions.openDialog(job, c.device.cfg.ID, "mock", "mock")
	if err != nil {
		t.Fatal(err)
	}
	admin := c.handler()
	device := c.registry.handler(c.device.handler(c, admin))
	for p, m := range d.Paths {
		for method := range m {
			p1 := strings.NewReplacer("{id}", strings.Repeat("c", 32), "{job}", strings.Repeat("d", 32), "{station}", "extra-station").Replace(p)
			if p == "/device/v1/dialog-sessions/{id}" {
				p1 = "/device/v1/dialog-sessions/" + dlg.ID
			}
			r := httptest.NewRequest(strings.ToUpper(method), p1, nil)
			w := httptest.NewRecorder()
			if strings.HasPrefix(p, "/device/") {
				r.Header.Set("X-Device-ID", c.device.cfg.ID)
				r.Header.Set("Authorization", "Bearer "+c.device.cfg.Token)
				device.ServeHTTP(w, r)
			} else {
				admin.ServeHTTP(w, r)
			}
			if w.Code == 404 {
				var payload struct {
					Error apiError `json:"error"`
				}
				_ = json.Unmarshal(w.Body.Bytes(), &payload)
				if p == "/device/v1/media/{id}" && payload.Error.Code == "media_missing" || p == "/device/v1/radio/{id}" && payload.Error.Code == "radio_not_found" {
					continue
				}
			}
			if w.Code == 404 || w.Code == 405 {
				t.Fatalf("missing route %s %s", method, p)
			}
		}
	}
}
