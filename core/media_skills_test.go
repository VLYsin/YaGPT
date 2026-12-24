package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestMediaVoiceChoice(t *testing.T) {
	for _, tc := range []struct{ text, path, json, id, op, key string }{{"Включи РАДИО  Рок!", "/v1/radio", `{"entries":[{"id":"rock","label":"Рок","url":"https://never.invalid/"}]}`, "rock", "radio_play", "radio_id"}, {"включи запись Тест", "/v1/media", `{"items":[{"id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","title":"Тест"}]}`, strings.Repeat("a", 32), "media_play", "media_id"}, {"включи локальную музыку Тест", "/v1/media", `{"items":[{"id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","title":"Тест"}]}`, strings.Repeat("a", 32), "media_play", "media_id"}} {
		posts := 0
		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer mock" {
				t.Error("wrong auth")
			}
			switch r.URL.Path {
			case tc.path:
				w.Write([]byte(tc.json))
			case "/v1/device/jobs":
				posts++
				var b map[string]string
				if json.NewDecoder(r.Body).Decode(&b) != nil || len(b) != 2 || b[tc.key] != tc.id || b["operation"] != tc.op {
					t.Error(b)
				}
				w.WriteHeader(201)
			default:
				t.Fatal(r.URL.Path)
			}
		})
		s := core{token: "mock"}
		for _, exec := range []bool{false, true} {
			v, ok := s.mediaVoiceCommand(context.Background(), h, tc.text, exec)
			if !ok || v.Executed != exec || v.Action[tc.key] != tc.id || (!exec && posts != 0) || (exec && posts != 1) {
				t.Fatal(v, posts)
			}
		}
	}
}
func TestMediaVoiceFailClosed(t *testing.T) {
	for _, tc := range []struct {
		text, catalog string
		wantGets      int
	}{{"включи радио рок", `{"entries":[{"id":"ok","label":"РОК"},{"id":"x","label":"рок"}]}`, 1}, {"включи радио рок", `{"entries":[{"id":"bad/path","label":"РОК"}]}`, 1}, {"включи радио ро", `{"entries":[{"id":"ok","label":"рок"}]}`, 1}, {"включи радио https://x.invalid", "", 0}, {"включи запись", "", 0}} {
		gets := 0
		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" {
				t.Fatal("unexpected POST")
			}
			gets++
			w.Write([]byte(tc.catalog))
		})
		v, ok := new(core).mediaVoiceCommand(context.Background(), h, tc.text, true)
		if !ok || v.Executed || gets != tc.wantGets {
			t.Fatal(v, gets)
		}
	}
}
func TestMediaVoiceRejectQueue(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			w.WriteHeader(409)
			return
		}
		w.Write([]byte(`{"entries":[{"id":"ok","label":"рок"}]}`))
	})
	v, _ := new(core).mediaVoiceCommand(context.Background(), h, "включи радио рок", true)
	if v.Executed {
		t.Fatal(v)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h = http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("cancelled call") })
	v, _ = new(core).mediaVoiceCommand(ctx, h, "включи радио рок", true)
	if v.Executed {
		t.Fatal(v)
	}
	if _, ok := new(core).mediaVoiceCommand(context.Background(), http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("unexpected call") }), "найди песню", true); ok {
		t.Fatal("claimed unrelated command")
	}
}
