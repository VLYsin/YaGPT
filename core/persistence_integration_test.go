package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// Register the same REST handlers against disposable state, not /state.
func utilityFixture(t *testing.T, dir, upstream string, now func() time.Time) *http.ServeMux {
	t.Helper()
	a, e := loadAlarms(filepath.Join(dir, "alarms.json"))
	if e != nil {
		t.Fatal(e)
	}
	a.now = now
	c := &core{token: "weather-test", alarms: a, device: &deviceGateway{cfg: deviceConfig{ID: "fixture"}}}
	st := newReminderStore(filepath.Join(dir, "reminders.json"))
	st.now = now
	sw := newStopwatchStore(filepath.Join(dir, "stopwatch.json"))
	sw.now = now
	v := newWeatherService(filepath.Join(dir, "location.json"))
	v.forecastURL = upstream
	m := http.NewServeMux()
	v.register(c, m)
	c.registerAlarms(m)
	c.registerNotes(m, newNoteStore(filepath.Join(dir, "notes.json")))
	c.registerReminders(m, st)
	c.registerStopwatch(m, sw)
	m.Handle("GET /ui/", http.StripPrefix("/ui/", http.FileServer(http.Dir("assets/ui"))))
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { respond(w, 200, map[string]any{"version": "0.12.3"}) })
	m.HandleFunc("GET /v1/status", c.protected(func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]any{"version": "0.12.3", "asr": "fixture", "tts": "fixture"})
	}))
	m.HandleFunc("GET /v1/time", c.protected(func(w http.ResponseWriter, r *http.Request) { respond(w, 200, map[string]any{"utc": now()}) }))
	m.HandleFunc("GET /v1/devices", c.protected(func(w http.ResponseWriter, r *http.Request) { respond(w, 200, map[string]any{"online": false}) }))
	m.HandleFunc("GET /v1/providers", c.protected(func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, []map[string]any{{"id": "mock", "available": true}})
	}))
	return m
}

func TestUtilityStateSurvivesReopen(t *testing.T) {
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.Write([]byte(syntheticForecast)) }))
	defer up.Close()
	dir := t.TempDir()
	now := time.Now().UTC()
	clock := func() time.Time { return now }
	m := utilityFixture(t, dir, up.URL, clock)
	req := func(method, path, body string, code int) []byte {
		t.Helper()
		w := weatherCall(m, method, path, body, true)
		if w.Code != code {
			t.Fatalf("%s %s => %d (%s)", method, path, w.Code, w.Body)
		}
		return w.Body.Bytes()
	}
	loc := `{"name":"FixtureTown","latitude":12.3,"longitude":45.6,"timezone":"Europe/Moscow"}`
	req("PUT", "/v1/location", loc, 200)
	req("GET", "/v1/weather", "", 200)
	req("PUT", "/v1/location", loc, 200)
	req("POST", "/v1/notes", `{"kind":"note","text":"fixture"}`, 201)
	due := now.Add(time.Hour).Format(time.RFC3339)
	req("POST", "/v1/reminders", `{"text":"fixture","due_at":"`+due+`","timezone":"Europe/Moscow"}`, 201)
	req("POST", "/v1/alarms", `{"label":"fixture","due_at":"`+due+`"}`, 201)
	req("POST", "/v1/timers", `{"label":"fixture","duration_seconds":3600}`, 201)
	req("POST", "/v1/stopwatch", `{"action":"start"}`, 200)
	now = now.Add(4 * time.Second)
	m = utilityFixture(t, dir, up.URL, clock)
	var forecast struct {
		Available bool
		Forecast  weatherResult
	}
	if e := json.Unmarshal(req("GET", "/v1/weather/cache", "", 200), &forecast); e != nil || !forecast.Available || !forecast.Forecast.Cached || calls.Load() != 1 {
		t.Fatal("cache not restored or external request")
	}
	for _, path := range []string{"/v1/notes", "/v1/reminders"} {
		var rows struct{ Items []json.RawMessage }
		if e := json.Unmarshal(req("GET", path, "", 200), &rows); e != nil || len(rows.Items) != 1 {
			t.Fatal(path, "not restored", e)
		}
	}
	var rows []alarm
	if e := json.Unmarshal(req("GET", "/v1/alarms", "", 200), &rows); e != nil || len(rows) != 2 {
		t.Fatal("alarms not restored", e)
	}
	snapshot := func(method, body string) stopwatchSnapshot {
		var x stopwatchSnapshot
		if e := json.Unmarshal(req(method, "/v1/stopwatch", body, 200), &x); e != nil {
			t.Fatal(e)
		}
		return x
	}
	if v := snapshot("GET", ""); !v.Running || v.Elapsed != 4000 {
		t.Fatal("running stopwatch lost", v)
	}
	if v := snapshot("POST", `{"action":"pause"}`); v.Running || v.Elapsed != 4000 {
		t.Fatal("pause", v)
	}
	now = now.Add(3 * time.Second)
	m = utilityFixture(t, dir, up.URL, clock)
	if v := snapshot("GET", ""); v.Running || v.Elapsed != 4000 {
		t.Fatal("paused stopwatch lost", v)
	}
	if v := snapshot("POST", `{"action":"reset"}`); v.Running || v.Elapsed != 0 {
		t.Fatal("reset", v)
	}
	if w := weatherCall(m, "GET", "/v1/stopwatch", "", false); w.Code != 401 {
		t.Fatal("stopwatch auth", w.Code)
	}
}

func TestUtilityBrowserPersistence(t *testing.T) {
	if os.Getenv("YAGPT_BROWSER_TEST") != "1" {
		t.Skip("explicit isolated browser test")
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(syntheticForecast)) }))
	defer up.Close()
	dir := t.TempDir()
	var handle atomic.Pointer[http.ServeMux]
	handle.Store(utilityFixture(t, dir, up.URL, time.Now))
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fixture/restart" && r.Method == "POST" {
			handle.Store(utilityFixture(t, dir, up.URL, time.Now))
			w.WriteHeader(204)
			return
		}
		handle.Load().ServeHTTP(w, r)
	}))
	defer app.Close()
	cmd := exec.Command("node", "scripts/utility-persistence-ui.js", app.URL)
	cmd.Env = os.Environ()
	out, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("browser test: %v\n%s", e, out)
	}
	t.Log(string(out))
}
