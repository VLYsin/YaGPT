package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWeatherRegionalSettingsAdminRoundTrip(t *testing.T) {
	v, h := weatherFixture(t)
	const data = `{"name":"Kazan","latitude":55.8,"longitude":49.1,"country":"Россия","region":"Татарстан","timezone":"Europe/Moscow","locale":"ru-RU"}`
	if w := weatherCall(h, "PUT", "/v1/location", data, true); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	for _, bad := range []string{strings.Replace(data, "Europe/Moscow", "Local", 1), strings.Replace(data, "Europe/Moscow", "Invalid/Zone", 1), strings.Replace(data, "ru-RU", "wrong", 1), strings.Replace(data, "Татарстан", `bad\nname`, 1)} {
		if w := weatherCall(h, "PUT", "/v1/location", bad, true); w.Code != 400 {
			t.Fatalf("invalid update: %v", w.Code)
		}
	}
	v = newWeatherService(v.path)
	h = http.NewServeMux()
	v.register(&core{token: "weather-test"}, h)
	w := weatherCall(h, "GET", "/v1/location", "", true)
	var saved struct{ Location weatherLocation }
	if json.Unmarshal(w.Body.Bytes(), &saved) != nil || saved.Location.Country != "Россия" || saved.Location.Region != "Татарстан" || saved.Location.Timezone != "Europe/Moscow" || saved.Location.Locale != "ru-RU" {
		t.Fatal(w.Body.String())
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("timezone") != "Europe/Moscow" || q.Get("latitude") != "55.8" || q.Get("longitude") != "49.1" {
			t.Error(q)
		}
		w.Write([]byte(syntheticForecast))
	}))
	defer srv.Close()
	v.forecastURL = srv.URL
	if w := weatherCall(h, "GET", "/v1/weather", "", true); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
}
