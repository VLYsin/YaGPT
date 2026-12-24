package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientPlaysServerReportVerbatim(t *testing.T) {
	for _, c := range []struct{ intent, text string }{{"music", "Поиск в Spotify."}, {"weather_report", "Завтра от 0 до 2 градусов."}} {
		calls := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if r.URL.Path != "/commands" {
				t.Error(r.URL.Path)
			}
			json.NewEncoder(w).Encode(map[string]string{"intent": c.intent, "text": c.text})
		}))
		client := &client{http: srv.Client(), base: srv.URL}
		got, e := client.answer(context.Background(), "тест", false)
		srv.Close()
		if got != c.text || e != nil || calls != 1 {
			t.Fatal(got, e, calls)
		}
	}
}
