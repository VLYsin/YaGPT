package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestWeatherSpeechAndIntent(t *testing.T) {
	var r weatherResult
	v, _ := weatherFixture(t)
	u := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(syntheticForecast)) }))
	defer u.Close()
	v.forecastURL = u.URL
	var e error
	r, e = v.forecast(context.Background(), weatherLocation{regionalSettings{}, "Secret city", 0, 0})
	if e != nil {
		t.Fatal(e)
	}
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	if txt := weatherSpeech(r, -1, now); txt != "Сейчас 0 градусов, пасмурно. Ощущается как -2 градуса. Ветер: 10 км/ч." {
		t.Fatal(txt)
	}
	if txt := weatherSpeech(r, 0, now); !strings.Contains(txt, "от -3 до 2 градусов") {
		t.Fatal(txt)
	}
	if txt := weatherSpeech(r, 1, now); !strings.Contains(txt, "нет") {
		t.Fatal(txt)
	}
	r.Timezone = "Asia/Tokyo"
	date := "2026-01-03"
	r.Daily[0].Date = date
	if txt := weatherSpeech(r, 1, now.Add(8*time.Hour)); !strings.HasPrefix(txt, "Завтра") {
		t.Fatal(txt)
	}
	for phrase, d := range map[string]int{"Какой сейчас ветер?": -1, "Как ощущается температура?": -1, "Погода": -1, "Прогноз погоды на завтра?": 1, "какая послезавтра погода": 2, "погоду сегодня": 0} {
		if n, ok := parseWeatherIntent(phrase); !ok || n != d {
			t.Fatal(phrase, n, ok)
		}
	}
	for _, txt := range []string{"не показывай погоду", "погода в личном адресе", "объясни слово погода"} {
		if _, ok := parseWeatherIntent(txt); ok {
			t.Fatal(txt)
		}
	}
}
func TestWeatherPrivatePreview(t *testing.T) {
	v, m := weatherFixture(t)
	var calls atomic.Int32
	u := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/find" {
			w.Write([]byte(`{"results":[{"name":"City","latitude":10,"longitude":20}]}`))
			return
		}
		if strings.Contains(r.URL.RawQuery, "City") || r.Header.Get("Authorization") != "" {
			t.Error("private details forwarded")
		}
		w.Write([]byte(syntheticForecast))
	}))
	defer u.Close()
	v.searchURL = u.URL + "/find"
	v.forecastURL = u.URL + "/forecast"
	sel := `{"query":"Town","index":0}`
	if w := weatherCall(m, "POST", "/v1/weather/preview", sel, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := weatherCall(m, "POST", "/v1/weather/preview", sel, true); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w := weatherCall(m, "GET", "/v1/location/search?q=Town", "", true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	for i := 0; i < 2; i++ {
		w := weatherCall(m, "POST", "/v1/weather/preview", sel, true)
		var res weatherResult
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &res) != nil || res.Cached != (i == 1) {
			t.Fatal(w.Body.String())
		}
	}
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
	loc, e := v.readLocation()
	if e != nil || loc != nil {
		t.Fatal("preview persisted")
	}
	if w := weatherCall(m, "DELETE", "/v1/location", "", true); w.Code != 204 {
		t.Fatal(w.Code)
	}
	if w := weatherCall(m, "POST", "/v1/weather/preview", sel, true); w.Code != 409 {
		t.Fatal(w.Code)
	}
}
