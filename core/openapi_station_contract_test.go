package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestOpenAPIListenerBoundary(t *testing.T) {
	c := testCore(t)
	primary := deviceConfig{ID: "test", Token: strings.Repeat("b", 64)}
	c.device = &deviceGateway{cfg: primary}
	admin := c.handler()
	station := c.device.handler(c, admin)
	req := httptest.NewRequest("POST", "/device/v1/jobs/"+strings.Repeat("c", 32)+"/playback", nil)
	req.Header.Set("Authorization", "Bearer "+c.token)
	w := httptest.NewRecorder()
	admin.ServeHTTP(w, req)
	if w.Code != 404 && w.Code != 405 {
		t.Fatalf("device-only EOF on admin listener: %d", w.Code)
	}
	req = httptest.NewRequest("GET", "/v1/device-registry", nil)
	req.Header.Set("Authorization", "Bearer "+primary.Token)
	req.Header.Set("X-Device-ID", primary.ID)
	w = httptest.NewRecorder()
	station.ServeHTTP(w, req)
	if w.Code != 404 {
		t.Fatalf("registry visible on device listener: %d", w.Code)
	}
}
func TestOpenAPIPlaybackReceiptAndRegistration(t *testing.T) {
	b, e := os.ReadFile("assets/openapi.json")
	if e != nil {
		t.Fatal(e)
	}
	var d struct {
		Paths map[string]map[string]struct {
			Security  []map[string][]string
			Responses map[string]json.RawMessage
		}
		Components struct {
			Schemas map[string]struct{ Properties map[string]json.RawMessage }
		}
	}
	if e = json.Unmarshal(b, &d); e != nil {
		t.Fatal(e)
	}
	eof := d.Paths["/device/v1/jobs/{id}/playback"]["post"]
	if len(eof.Security) != 1 || len(eof.Security[0]) != 2 {
		t.Fatal("device endpoint must require two credentials together")
	}
	for _, key := range []string{"deviceBearer", "deviceID"} {
		if _, ok := eof.Security[0][key]; !ok {
			t.Fatal(key)
		}
	}
	for _, code := range []string{"204", "400", "401", "404", "409", "410", "503"} {
		if len(eof.Responses[code]) == 0 {
			t.Fatal(code)
		}
	}
	if len(d.Components.Schemas["Job"].Properties["playback_finished_at"]) == 0 || len(d.Components.Schemas["DeviceRegistration"].Properties["token_sha256"]) == 0 {
		t.Fatal("missing job receipt or digest")
	}
	for path, methods := range map[string][]string{"/v1/device-registry": {"get", "post"}, "/v1/device-registry/{id}": {"delete"}, "/v1/device-registry/{station}/jobs": {"get", "post"}, "/v1/device-registry/{station}/jobs/{job}": {"get"}} {
		for _, m := range methods {
			if _, ok := d.Paths[path][m]; !ok {
				t.Errorf("%s %s", m, path)
			}
		}
	}
}
