package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCalendarDSTAndIsolation(t *testing.T) {
	c := testCore(t)
	s := &calendarStore{path: filepath.Join(t.TempDir(), "calendar.json")}
	h := http.NewServeMux()
	c.registerCalendar(h, s)
	invoke := func(method, path, body, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	const path = "/v1/calendar/events"
	const payload = `{"title":"Встреча","start_at":"2026-03-28T23:30:00Z","end_at":"2026-03-29T22:30:00Z","timezone":"Europe/Berlin"}`
	if got := invoke("POST", path, payload, "device-secret").Code; got != 401 {
		t.Fatal(got)
	}
	w := invoke("POST", path, payload, c.token)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	var x calendarEvent
	if json.Unmarshal(w.Body.Bytes(), &x) != nil || x.ID == "" {
		t.Fatal("invalid id")
	}
	if st, e := os.Stat(s.path); e != nil || st.Mode().Perm() != 0600 {
		t.Fatal("private store expected")
	}
	// Crosses both local midnight and the spring DST transition, up to 00:30 on Monday.
	for _, q := range []string{"from=2026-03-29&to=2026-03-30", "from=2026-03-30&to=2026-03-31"} {
		w = invoke("GET", path+"?timezone=Europe%2FBerlin&"+q, "", c.token)
		if w.Code != 200 || !strings.Contains(w.Body.String(), x.ID) {
			t.Fatal(w.Body.String())
		}
	}
	if w = invoke("GET", path+"?from=2026-03-29&to=2029-03-30", "", c.token); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w = invoke("DELETE", path+"/"+x.ID, "", "device-secret"); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w = invoke("DELETE", path+"/"+x.ID, "", c.token); w.Code != 204 {
		t.Fatal(w.Code)
	}
	if w = invoke("DELETE", path+"/"+x.ID, "", c.token); w.Code != 404 {
		t.Fatal(w.Code)
	}
}
func TestCalendarVoiceWallTime(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	s := &calendarStore{path: filepath.Join(t.TempDir(), "calendar.json")}
	for _, day := range []string{"2026-03-28", "2026-10-24"} {
		now, _ := time.ParseInLocation("2006-01-02", day, loc)
		out, ok := s.voice("добавь в календарь завтра в 02:30 Проверка", now, loc, true)
		if !ok || out.Executed {
			t.Fatal(out)
		}
	}
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, loc)
	a, ok := s.voice("добавь в календарь завтра в 09:30 Проверка", now, loc, false)
	if !ok || a.Executed {
		t.Fatal(a)
	}
	if _, e := os.Stat(s.path); !os.IsNotExist(e) {
		t.Fatal("preview mutated file")
	}
	a, _ = s.voice("добавь в календарь завтра в 09:30 Проверка", now, loc, true)
	if !a.Executed {
		t.Fatal(a)
	}
	other := &calendarStore{path: s.path}
	a, _ = other.voice("календарь на завтра", now, loc, false)
	if !strings.Contains(a.Text, "Проверка") {
		t.Fatal(a)
	}
	a, _ = other.voice("календарь на сегодня", now, loc, false)
	if a.Text != "Событий нет." {
		t.Fatal(a)
	}
	if e := os.Chmod(s.path, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e := other.between(now, now.AddDate(0, 0, 3)); e == nil {
		t.Fatal("insecure store accepted")
	}
}
