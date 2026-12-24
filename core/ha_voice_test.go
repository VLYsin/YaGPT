package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestHAVoiceCommands(t *testing.T) {
	for _, tc := range []struct {
		text            string
		execute         bool
		resolveCode     int
		entity          string
		ack             bool
		resolved, posts int
		done            bool
	}{
		{"Включи свет в кухне.", false, 200, "light.kitchen", true, 1, 0, false},
		{"ВЫКЛЮЧИ лампу!", true, 200, "light.lamp", true, 1, 1, true},
		{"включи свет и выключи лампу", true, 200, "light.lamp", true, 0, 0, false},
		{"не включи лампу", true, 200, "light.lamp", true, 0, 0, false},
		{"включи light.lamp", true, 200, "light.lamp", true, 0, 0, false},
		{"включи гараж", true, 200, "cover.garage", true, 1, 0, false},
		{"включи лампу", true, 409, "", false, 1, 0, false},
		{"включи лампу", true, 403, "", false, 1, 0, false},
		{"включи лампу", true, 404, "", false, 1, 0, false},
		{"включи лампу", true, 200, "light.lamp", false, 1, 1, false},
	} {
		t.Run(tc.text, func(t *testing.T) {
			resolved, posts := 0, 0
			s := &core{token: "test"}
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer test" {
					t.Fatal("unexpected auth/method")
				}
				var q map[string]string
				if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
					t.Fatal(err)
				}
				switch r.URL.Path {
				case "/v1/ha/resolve":
					resolved++
					if len(q) != 2 || q["name"] == "" {
						t.Fatal(q)
					}
					respond(w, tc.resolveCode, map[string]any{"preview": true, "entity_id": tc.entity, "action": q["action"]})
				case "/v1/ha/action":
					posts++
					if len(q) != 2 || q["entity_id"] != tc.entity {
						t.Fatal(q)
					}
					respond(w, 200, map[string]any{"accepted": tc.ack, "entity_id": tc.entity, "action": q["action"]})
				default:
					t.Fatal(r.URL.Path)
				}
			})
			out, matched := s.haVoiceCommand(context.Background(), h, tc.text, tc.execute)
			if matched != (tc.resolved > 0) || out.Executed != tc.done || posts != tc.posts || resolved != tc.resolved {
				t.Fatalf("out=%+v matched=%t resolved=%d posts=%d", out, matched, resolved, posts)
			}
		})
	}
}
