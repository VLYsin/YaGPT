package main

import (
	"encoding/json"
	"os"
	"testing"
)

func TestOpenAPIVoiceProfileAndStreamContracts(t *testing.T) {
	b, e := os.ReadFile("assets/openapi.json")
	if e != nil {
		t.Fatal(e)
	}
	var s struct {
		Paths map[string]map[string]struct {
			Responses map[string]struct{ Content map[string]json.RawMessage }
		}
		Components struct {
			Schemas map[string]struct {
				Properties map[string]json.RawMessage
				Required   []string
			}
		}
	}
	if e = json.Unmarshal(b, &s); e != nil {
		t.Fatal(e)
	}
	for path, method := range map[string]string{"/v1/voice": "post", "/v1/voice/integrations": "get", "/v1/events": "get", "/v1/chat/stream": "post"} {
		op, ok := s.Paths[path][method]
		if !ok {
			t.Errorf("missing %s %s", method, path)
			continue
		}
		if _, ok := op.Responses["401"]; !ok {
			t.Errorf("%s missing 401", path)
		}
		if path == "/v1/events" || path == "/v1/chat/stream" {
			if _, ok := op.Responses["200"].Content["text/event-stream"]; !ok {
				t.Errorf("%s missing SSE", path)
			}
		}
	}
	for _, removed := range []string{"/v1/asr/profiles", "/v1/tts/voices", "/v1/voice/settings", "/v1/voice/stream"} {
		if _, ok := s.Paths[removed]; ok {
			t.Errorf("removed local speech endpoint still documented: %s", removed)
		}
	}
}

func TestOpenAPILocalPlaylistContract(t *testing.T) {
	b, e := os.ReadFile("assets/openapi.json")
	if e != nil {
		t.Fatal(e)
	}
	var s struct {
		Paths map[string]map[string]json.RawMessage
	}
	if e = json.Unmarshal(b, &s); e != nil {
		t.Fatal(e)
	}
	for path, methods := range map[string][]string{"/v1/playlists": {"get"}, "/v1/playlists/{id}": {"get", "put", "delete"}, "/v1/media/queue": {"get"}, "/v1/media/queue/action": {"post"}} {
		for _, method := range methods {
			if len(s.Paths[path][method]) == 0 {
				t.Errorf("missing %s %s", method, path)
			}
		}
	}
}
