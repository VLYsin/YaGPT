package main

import (
	"context"
	"net/http"
	"testing"
)

func TestReminderVoicePreview(t *testing.T) {
	s := &core{token: "test", device: &deviceGateway{cfg: deviceConfig{ID: "mini"}}}
	posts := 0
	m := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/reminders" || r.Header.Get("Authorization") != "Bearer test" {
			t.Fatal("unexpected request")
		}
		posts++
		w.WriteHeader(201)
	})
	for _, exec := range []bool{false, true} {
		v, ok := s.reminderVoiceCommand(context.Background(), m, "напомни Проверить чай через 5 минут", "UTC", exec)
		if !ok || v.Executed != exec {
			t.Fatal(v)
		}
	}
	if posts != 1 {
		t.Fatal(posts)
	}
}
