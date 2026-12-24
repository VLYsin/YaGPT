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

func TestReminderLifecycle(t *testing.T) {
	dir := t.TempDir()
	st := newReminderStore(filepath.Join(dir, "r"))
	q := newDeviceJobQueue(filepath.Join(dir, "q"))
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	st.now = clock
	q.now = clock
	c := &core{token: "test", device: &deviceGateway{cfg: deviceConfig{ID: "demo"}}}
	m := http.NewServeMux()
	c.registerReminders(m, st)
	req := func(method, path, body string, auth bool, code int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if auth {
			r.Header.Set("Authorization", "Bearer test")
		}
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s => %d %s", method, path, w.Code, w.Body)
		}
		return w.Body.Bytes()
	}
	path := "/v1/reminders"
	req("GET", path, "", false, 401)
	req("POST", path, `{"text":"x","due_at":"2029-01-01T00:00:00Z"}`, true, 400)
	req("POST", path, `{"text":"x","due_at":"2030-01-01T12:01:00Z","timezone":"Bogus/Time"}`, true, 400)
	req("POST", path, `{"text":"x","due_at":"2030-01-01T12:01:00Z","unlisted":true}`, true, 400)
	add := func() reminder {
		t.Helper()
		var v reminder
		e := json.Unmarshal(req("POST", path, `{"text":"тест","due_at":"2030-01-01T12:01:00Z"}`, true, 201), &v)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	v := add()
	other := add()
	req("DELETE", path+"/"+other.ID, "", true, 204)
	req("DELETE", path+"/"+other.ID, "", true, 404)
	if e := st.tick(q); e != nil || len(q.rows) != 0 {
		t.Fatal("early delivery", e)
	}
	old, e := os.ReadFile(st.path)
	if e != nil {
		t.Fatal(e)
	}
	now = now.Add(time.Minute)
	if e = st.tick(q); e != nil {
		t.Fatal(e)
	}
	if len(q.rows) != 1 || q.rows[0].DeviceID != "demo" || q.rows[0].Operation != "say" || q.rows[0].ID != reminderJobID(v) || st.rows[0].LastEvent != "queued" {
		t.Fatal("incorrect delivery")
	}
	// Simulate process loss after queue fsync but before reminder checkpoint.
	if e = os.WriteFile(st.path, old, 0600); e != nil {
		t.Fatal(e)
	}
	st = newReminderStore(st.path)
	st.now = clock
	q = newDeviceJobQueue(q.path)
	q.now = clock
	if e = st.tick(q); e != nil || len(q.rows) != 1 || st.rows[0].State != "finished" {
		t.Fatal("duplicate/unfinished after recovery", e)
	}
	if fi, e := os.Stat(st.path); e != nil || fi.Mode().Perm() != 0600 {
		t.Fatal("permissions", e)
	}
}
func TestReminderMissedAndDST(t *testing.T) {
	d := t.TempDir()
	st := newReminderStore(filepath.Join(d, "r"))
	q := newDeviceJobQueue(filepath.Join(d, "q"))
	due := time.Date(2030, 3, 30, 1, 30, 0, 0, time.UTC)
	st.now = func() time.Time { return due.Add(6 * time.Minute) }
	v := reminder{reminderInput: reminderInput{Text: "test", Due: due, Repeat: "daily", Timezone: "Europe/Berlin"}, ID: strings.Repeat("a", 32), Device: "demo", State: "scheduled"}
	if e := st.save([]reminder{v}); e != nil {
		t.Fatal(e)
	}
	if e := st.tick(q); e != nil {
		t.Fatal(e)
	}
	if len(q.rows) != 0 || st.rows[0].LastEvent != "missed" || st.rows[0].Due.Format(time.RFC3339) != "2030-04-01T00:30:00Z" {
		t.Fatalf("missed DST transition: %+v", st.rows)
	}
}
func TestReminderQueueBackpressure(t *testing.T) {
	d := t.TempDir()
	st := newReminderStore(filepath.Join(d, "r"))
	q := newDeviceJobQueue(filepath.Join(d, "q"))
	q.loaded = true
	now := time.Now().UTC()
	st.now = func() time.Time { return now }
	q.now = st.now
	for i := 0; i < pendingCap; i++ {
		q.rows = append(q.rows, stationJob{Status: "queued", Expires: now.Add(time.Minute)})
	}
	st.loaded = true
	st.rows = []reminder{{reminderInput: reminderInput{Text: "x", Due: now, Timezone: "UTC", Repeat: "once"}, State: "scheduled", Device: "mini", ID: strings.Repeat("c", 32)}}
	if e := st.tick(q); e != errReminderFull || st.rows[0].State != "scheduled" {
		t.Fatal("lost while full", e)
	}
	q.rows = nil
	if e := st.tick(q); e != nil || st.rows[0].State != "finished" || len(q.rows) != 1 {
		t.Fatal("retry", e)
	}
}
