package main

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// Separate allowlist is deliberate: copying an admin operation into the station
// documentation must not automatically extend its public, device-facing contract.
func TestOpenAPIDeviceAllowlistAndScopes(t *testing.T) {
	var d struct {
		Paths map[string]map[string]struct {
			Security   []map[string][]string
			Servers    []struct{ URL string }
			Scopes     []string `json:"x-station-scopes"`
			Parameters []struct {
				Name   string
				Schema struct{ Maximum int }
			}
		}
	}
	raw, err := os.ReadFile("assets/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	routes := map[string]string{"heartbeat": "get post", "capabilities": "get", "lighting-profile": "get", "turn": "post", "turn-stream": "post", "stt": "post", "tts": "post", "chat": "post", "voice": "post", "commands": "post", "weather": "get", "alarms": "get", "alarms/{id}/ack": "post", "media/{id}": "get head", "radio/{id}": "get", "jobs": "get", "jobs/{id}/ack": "post", "jobs/{id}/playback": "post", "dialog-sessions": "post", "dialog-sessions/{id}": "delete"}
	sec := []map[string][]string{{"deviceBearer": {}, "deviceID": {}}}
	for path, ops := range d.Paths {
		if !strings.HasPrefix(path, "/device/") {
			continue
		}
		short := strings.TrimPrefix(path, "/device/v1/")
		methods, ok := routes[short]
		if !ok {
			t.Fatalf("undocumented scope: %s", path)
		}
		delete(routes, short)
		if len(ops) != len(strings.Fields(methods)) {
			t.Fatalf("unexpected methods: %s", path)
		}
		for _, m := range strings.Fields(methods) {
			op, ok := ops[m]
			if !ok || !reflect.DeepEqual(op.Security, sec) || len(op.Servers) != 1 || !strings.HasPrefix(op.Servers[0].URL, "https://") {
				t.Fatalf("wrong auth/listener for %s %s", m, path)
			}
			scopes := []string{"primary"}
			if short == "heartbeat" || short == "jobs" || short == "jobs/{id}/ack" {
				scopes = append(scopes, "secondary")
			}
			if !reflect.DeepEqual(op.Scopes, scopes) {
				t.Fatalf("wrong scope for %s", path)
			}
			if short == "jobs" && (len(op.Parameters) != 1 || op.Parameters[0].Name != "wait_ms" || op.Parameters[0].Schema.Maximum != 10000) {
				t.Fatal("long poll parameter")
			}
			for _, p := range op.Parameters {
				if p.Name == "provider" || p.Name == "model" || p.Name == "timezone" || p.Name == "due" {
					t.Fatalf("admin-only query: %s %s", path, p.Name)
				}
			}
		}
	}
	if len(routes) != 0 {
		t.Fatalf("missing routes: %+v", routes)
	}
}
