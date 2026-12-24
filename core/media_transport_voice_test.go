package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestMediaTransportVoice(t *testing.T) {
	c := &core{}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Fatal("unexpected action ", r.URL.Path) })
	for phrase, op := range map[string]string{"Что сейчас играет?": "playback_status", "Поставь музыку на паузу": "playback_pause", "продолжи воспроизведение": "playback_resume", "останови плеер": "playback_stop"} {
		for _, ex := range []bool{false, true} {
			out, ok := c.mediaTransportVoice(context.Background(), h, phrase, ex)
			if !ok || out.Action["operation"] != op || out.Intent != "device_action" || out.Executed {
				t.Fatal(phrase, out)
			}
		}
	}
	for _, p := range []string{"не продолжи музыку", "не ставь музыку на паузу", "продолжи музыку и выключи свет", "останови таймер", "выключи свет", "что сейчас играет и поставь на паузу", "что в очереди на завтра"} {
		if _, ok := c.mediaTransportVoice(context.Background(), h, p, true); ok {
			t.Fatal(p)
		}
	}
	for _, p := range []string{"Что в очереди?", "Покажи очередь воспроизведения"} {
		for _, ex := range []bool{false, true} {
			calls := 0
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" {
					t.Fatal(r.Method)
				}
				calls++
				switch r.URL.Path {
				case "/v1/media/queue":
					io.WriteString(w, `{"cursor":{"index":2},"track":{"kind":"radio","id":"mayak"}}`)
				case "/v1/radio/mayak":
					io.WriteString(w, `{"id":"mayak","label":"Маяк"}`)
				default:
					t.Fatal(r.URL.Path)
				}
			})
			out, ok := c.mediaTransportVoice(context.Background(), h, p, ex)
			if !ok || calls != 2 || out.Executed || out.Action != nil || !strings.Contains(out.Text, "«Маяк», позиция 3") {
				t.Fatal(p, out, calls)
			}
		}
	}
}
