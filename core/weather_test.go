package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const syntheticForecast = `{"timezone":"Etc/UTC","current":{"time":"2026-01-01T10:00","temperature_2m":0,"apparent_temperature":-2,"relative_humidity_2m":80,"wind_speed_10m":10,"weather_code":3},"daily":{"time":["2026-01-01"],"temperature_2m_min":[-3],"temperature_2m_max":[2],"weather_code":[3]}}`

func weatherCall(h http.Handler, m, path, body string, auth bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(m, path, strings.NewReader(body))
	if auth {
		r.Header.Set("Authorization", "Bearer weather-test")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func weatherFixture(t *testing.T) (*weatherService, *http.ServeMux) {
	t.Helper()
	v := newWeatherService(filepath.Join(t.TempDir(), "location.json"))
	m := http.NewServeMux()
	v.register(&core{token: "weather-test"}, m)
	return v, m
}
func TestWeatherIntegration(t *testing.T) {
	v, m := weatherFixture(t)
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Error("credential leaked")
		}
		switch r.URL.Path {
		case "/forecast":
			if r.URL.Query().Get("latitude") != "12.3" || r.URL.Query().Get("longitude") != "-45.7" || r.URL.Query().Get("forecast_days") != "7" {
				t.Error("unexpected forecast query")
			}
			w.Write([]byte(syntheticForecast))
		case "/search":
			if r.URL.Query().Get("name") != "Test Town" {
				t.Error("bad search")
			}
			w.Write([]byte(`{"results":[{"name":"Test Town","latitude":12.345,"longitude":-45.678,"country":"Test","admin1":"Region"}]}`))
		default:
			t.Error("bad path")
		}
	}))
	defer upstream.Close()
	v.forecastURL = upstream.URL + "/forecast"
	v.searchURL = upstream.URL + "/search"
	if w := weatherCall(m, "GET", "/v1/weather", "", false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := weatherCall(m, "GET", "/v1/weather", "", true); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w := weatherCall(m, "PUT", "/v1/location", `{"name":"Test","latitude":12}`, true); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := weatherCall(m, "PUT", "/v1/location", `{"name":"Test","latitude":12.3456,"longitude":-45.6789}`, true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if calls.Load() != 0 {
		t.Fatal("save issued an external request")
	}
	st, e := os.Stat(v.path)
	if e != nil || st.Mode().Perm() != 0600 {
		t.Fatal(e)
	}
	persisted, e := newWeatherService(v.path).readLocation()
	if e != nil || persisted.Latitude != 12.3 || persisted.Longitude != -45.7 {
		t.Fatal("imprecise persistence", e)
	}
	for i := 0; i < 2; i++ {
		w := weatherCall(m, "GET", "/v1/weather", "", true)
		var out weatherResult
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Cached != (i == 1) || out.Current.Temp == nil || *out.Current.Temp != 0 || out.SourceURL != weatherURL || len(out.Daily) != 1 {
			t.Fatal(w.Body.String())
		}
	}
	if calls.Load() != 1 {
		t.Fatal("forecast cache failed")
	}
	v.cached.FetchedAt = time.Now().Add(-weatherTTL - time.Second)
	if w := weatherCall(m, "GET", "/v1/weather", "", true); w.Code != 200 || calls.Load() != 2 {
		t.Fatal("TTL did not expire")
	}
	for i := 0; i < 2; i++ {
		w := weatherCall(m, "GET", "/v1/location/search?q=Test%20Town", "", true)
		var out struct{ Results []placeResult }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Results) != 1 || out.Results[0].Name != "Test Town" || out.Results[0].Latitude != 12.3 || out.Results[0].Longitude != -45.7 {
			t.Fatal(w.Body.String())
		}
	}
	if calls.Load() != 3 {
		t.Fatal("search cache failed")
	}
	if w := weatherCall(m, "DELETE", "/v1/location", "", true); w.Code != 204 {
		t.Fatal(w.Code)
	}
	if w := weatherCall(m, "GET", "/v1/weather", "", true); w.Code != 409 || calls.Load() != 3 {
		t.Fatal("stale location")
	}
}
func TestWeatherRejectBadProviderData(t *testing.T) {
	for _, payload := range []string{"{}", `{"current":{"time":"2026-01-01","temperature_2m":null}}`, strings.Repeat("x", 70000)} {
		t.Run("invalid", func(t *testing.T) {
			v, _ := weatherFixture(t)
			u := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(payload)) }))
			defer u.Close()
			v.forecastURL = u.URL
			if _, e := v.forecast(context.Background(), weatherLocation{regionalSettings{}, "Test", 0, 0}); e == nil {
				t.Fatal("accepted bad data")
			}
		})
	}
}
func TestWeatherConcurrentDelete(t *testing.T) {
	v, m := weatherFixture(t)
	started, release := make(chan struct{}), make(chan struct{})
	u := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.Write([]byte(syntheticForecast))
	}))
	defer u.Close()
	v.forecastURL = u.URL
	if w := weatherCall(m, "PUT", "/v1/location", `{"name":"Test","latitude":0,"longitude":0}`, true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	done := make(chan int, 1)
	go func() { done <- weatherCall(m, "GET", "/v1/weather", "", true).Code }()
	<-started
	if w := weatherCall(m, "GET", "/v1/weather", "", true); w.Code != 429 {
		t.Error(w.Code)
	}
	if w := weatherCall(m, "DELETE", "/v1/location", "", true); w.Code != 204 {
		t.Error(w.Code)
	}
	close(release)
	if code := <-done; code != 409 {
		t.Fatal("returned discarded location", code)
	}
}
func TestWeatherRateAndMissingCoordinates(t *testing.T) {
	v, m := weatherFixture(t)
	u := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("name") == "Zero" {
			w.Write([]byte(`{"results":[{"name":"bad","latitude":0},{"name":"zero","latitude":0,"longitude":0}]}`))
			return
		}
		w.WriteHeader(429)
	}))
	defer u.Close()
	v.forecastURL = u.URL
	v.searchURL = u.URL
	w := weatherCall(m, "GET", "/v1/location/search?q=Zero", "", true)
	var out struct{ Results []placeResult }
	if json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Results) != 1 || out.Results[0].Name != "zero" {
		t.Fatal(w.Body.String())
	}
	weatherCall(m, "PUT", "/v1/location", `{"name":"Zero","latitude":0,"longitude":0}`, true)
	for _, p := range []string{"/v1/weather", "/v1/location/search?q=Limit"} {
		if w := weatherCall(m, "GET", p, "", true); w.Code != 429 {
			t.Fatal(p, w.Code)
		}
	}
}

func TestWeatherSelectedCacheRestartAndExpiry(t *testing.T) {
	v, m := weatherFixture(t)
	u := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(syntheticForecast)) }))
	defer u.Close()
	v.forecastURL = u.URL
	put := func(m *http.ServeMux, body string) {
		t.Helper()
		if w := weatherCall(m, "PUT", "/v1/location", body, true); w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	put(m, `{"name":"Test","latitude":1.123,"longitude":2.123}`)
	if w := weatherCall(m, "GET", "/v1/weather", "", true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	st, err := os.Stat(v.path + ".forecast")
	if err != nil || st.Mode().Perm() != 0600 || st.Size() > 8192 {
		t.Fatal("cache file", err)
	}
	v = newWeatherService(v.path)
	m = http.NewServeMux()
	v.register(&core{token: "weather-test"}, m)
	var calls atomic.Int32
	unavailable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); w.WriteHeader(503) }))
	defer unavailable.Close()
	v.forecastURL = unavailable.URL
	check := func(want string) {
		t.Helper()
		w := weatherCall(m, "GET", "/v1/weather", "", true)
		var r weatherResult
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || !r.Cached || r.Freshness != want || r.Location.Name != "Test" {
			t.Fatal(w.Code, w.Body.String())
		}
		if want == "stale" && !strings.Contains(weatherSpeech(r, -1, time.Now()), "Свежих данных о погоде нет") {
			t.Fatal("stale speech")
		}
	}
	check("fresh")
	if calls.Load() != 0 {
		t.Fatal("restart requested weather")
	}
	v.cached.FetchedAt = time.Now().Add(-weatherTTL - time.Minute)
	check("stale")
	v.cached.FetchedAt = time.Now().Add(-weatherStaleLimit)
	if w := weatherCall(m, "GET", "/v1/weather", "", true); w.Code != 502 {
		t.Fatal("expired", w.Code)
	}
	v.cached.FetchedAt = time.Now().Add(time.Hour)
	if w := weatherCall(m, "GET", "/v1/weather", "", true); w.Code != 502 {
		t.Fatal("future", w.Code)
	}
	put(m, `{"name":"Elsewhere","latitude":3,"longitude":4}`)
	if _, e := os.Stat(v.path + ".forecast"); !os.IsNotExist(e) {
		t.Fatal("old location persisted")
	}
	if w := weatherCall(m, "GET", "/v1/weather", "", true); w.Code != 502 {
		t.Fatal("wrong location reused", w.Code)
	}
}
