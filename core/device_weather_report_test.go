package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDeviceWeatherReportsAndSpotify(t *testing.T) {
	s := testCore(t)
	d := &deviceGateway{cfg: deviceConfig{ID: "station", Token: strings.Repeat("b", 64), Provider: "mock", Timezone: "UTC"}}
	now := time.Now().UTC()
	temp, feels := 2.0, -0.2
	code := 3
	wth := weatherResult{Timezone: "UTC", FetchedAt: now, Current: weatherNow{Time: now.Format("2006-01-02T15:04"), Temp: &temp, Feels: &feels, Code: &code}, Daily: []weatherDay{{Date: now.AddDate(0, 0, 1).Format("2006-01-02"), Min: &feels, Max: &temp}}}
	admin := s.handler()
	status := 200
	calls := 0
	h := d.handler(s, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/weather" {
			calls++
			respond(w, status, wth)
			return
		}
		admin.ServeHTTP(w, r)
	}))
	for _, c := range []struct {
		text, out, intent string
		stale             bool
		status            int
	}{{"Какая погода?", "2 градуса, пасмурно. Ощущается как 0 градусов", "weather_report", false, 200}, {"Погода завтра", "Завтра от 0 до 2 градусов", "weather_report", false, 200}, {"Какая погода?", "Последнее обновление", "weather_report", true, 200}, {"погода", "местоположение", "weather_report", false, 409}, {"Найди музыку джаз", "Spotify", "music", false, 200}} {
		status = c.status
		wth.Freshness = "fresh"
		if c.stale {
			wth.Freshness = "stale"
		}
		b, _ := json.Marshal(map[string]string{"text": c.text})
		r := httptest.NewRequest("POST", "/device/v1/commands", strings.NewReader(string(b)))
		r.Header.Set("Authorization", "Bearer "+d.cfg.Token)
		r.Header.Set("X-Device-ID", "station")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var cmd localCommand
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &cmd) != nil || cmd.Intent != c.intent || !strings.Contains(cmd.Text, c.out) {
			t.Fatal(c.text, w.Body.String())
		}
	}
	if calls != 4 {
		t.Fatal(calls)
	}
}
