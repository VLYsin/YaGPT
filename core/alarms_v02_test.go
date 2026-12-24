package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func mustAlarmFixtureTime(t *testing.T, s string) time.Time {
	t.Helper()
	d, e := time.Parse(time.RFC3339, s)
	if e != nil {
		t.Fatal(e)
	}
	return d
}
func TestAlarmV02TimerReplayRestart(t *testing.T) {
	c := testCore(t)
	now := mustAlarmFixtureTime(t, "2026-01-03T11:00:00Z")
	c.alarms.now = func() time.Time { return now }
	w := call(c, "POST", "/v1/timers", `{"duration_seconds":3}`, true)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	var v alarm
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || v.Kind != "timer" || v.Label != "Таймер" || !v.DueAt.Equal(now.Add(3*time.Second)) {
		t.Fatal(v, err)
	}
	if call(c, "GET", "/v1/timers?due=true", "", true).Body.String() != "[]\n" {
		t.Fatal("not due")
	}
	now = now.Add(4 * time.Second)
	if !strings.Contains(call(c, "GET", "/v1/alarms?due=true", "", true).Body.String(), v.ID) {
		t.Fatal("overdue timer missing")
	}
	load := func() {
		a, e := loadAlarms(c.alarms.path)
		if e != nil {
			t.Fatal(e)
		}
		a.now = func() time.Time { return now }
		c.alarms = a
	}
	load()
	base := "/v1/alarms/" + v.ID
	occ := v.DueAt.Format(time.RFC3339Nano)
	body := fmt.Sprintf(`{"seconds":60,"due_at":%q}`, occ)
	w = call(c, "POST", base+"/snooze", body, true)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var snoozed alarm
	_ = json.Unmarshal(w.Body.Bytes(), &snoozed)
	now = now.Add(10 * time.Second)
	w = call(c, "POST", base+"/snooze", body, true)
	var again alarm
	_ = json.Unmarshal(w.Body.Bytes(), &again)
	if w.Code != 200 || !again.DueAt.Equal(snoozed.DueAt) {
		t.Fatal("snooze retry changed deadline")
	}
	if w = call(c, "POST", base+"/ack?due_at="+url.QueryEscape(occ), "", true); w.Code != 409 {
		t.Fatal("stale ack", w.Code)
	}
	now = snoozed.DueAt.Add(time.Second)
	load()
	ack := base + "/ack?due_at=" + url.QueryEscape(snoozed.DueAt.Format(time.RFC3339Nano))
	for i := 0; i < 2; i++ {
		if w = call(c, "POST", ack, "", true); w.Code != 200 {
			t.Fatal(w.Body.String())
		}
	}
	load()
	if got := call(c, "GET", "/v1/timers?due=true", "", true).Body.String(); got != "[]\n" {
		t.Fatal(got)
	}
}
func TestAlarmV02DST(t *testing.T) {
	l, ok := alarmLocation("Europe/Berlin")
	if !ok {
		t.Fatal("timezone")
	}
	for _, tc := range []struct{ anchor, now, want string }{
		// Nonexistent 02:30 on spring transition: skip one local day.
		{"2026-03-28T02:30:00+01:00", "2026-03-28T02:31:00+01:00", "2026-03-30T02:30:00+02:00"},
		// Repeated 02:30: first occurrence only.
		{"2026-10-24T02:30:00+02:00", "2026-10-24T02:32:00+02:00", "2026-10-25T02:30:00+02:00"},
		// After first autumn occurrence do not ring twice in the repeated hour.
		{"2026-10-25T02:30:00+02:00", "2026-10-25T02:31:00+02:00", "2026-10-26T02:30:00+01:00"},
		// Device returns after a multi-day outage; skip past days, next day today, if future.
		{"2025-12-01T10:00:00+01:00", "2026-07-14T09:00:00+02:00", "2026-07-14T10:00:00+02:00"},
	} {
		got, ok := nextDaily(mustAlarmFixtureTime(t, tc.anchor), mustAlarmFixtureTime(t, tc.now), l)
		if !ok || !got.Equal(mustAlarmFixtureTime(t, tc.want)) {
			t.Fatalf("%v: got %v", tc, got)
		}
	}
}
func TestAlarmV02SnoozePreservesDailyClock(t *testing.T) {
	c := testCore(t)
	now := mustAlarmFixtureTime(t, "2026-03-27T23:57:00+01:00")
	c.alarms.now = func() time.Time { return now }
	v, e := c.alarms.createAlarm("x", now.Add(time.Minute), "daily", "Europe/Berlin")
	if e != nil {
		t.Fatal(e)
	}
	now = now.Add(2 * time.Minute)
	x, p := c.alarms.change(v.ID, "snooze", &v.DueAt, 600)
	if p != nil {
		t.Fatal(p)
	}
	now = x.DueAt
	y, p := c.alarms.change(v.ID, "ack", &x.DueAt, 0)
	if p != nil || !y.DueAt.Equal(mustAlarmFixtureTime(t, "2026-03-28T23:58:00+01:00")) {
		t.Fatal(y, p)
	}
}
func TestAlarmV02ConcurrencyAndValidation(t *testing.T) {
	c := testCore(t)
	for _, tc := range []struct {
		method, path, body string
		code               int
	}{
		{"POST", "/v1/timers", `{"duration_seconds":0}`, 400}, {"POST", "/v1/timers", `{"duration_seconds":31536001}`, 400}, {"GET", "/v1/timers?due=1", "", 400},
		{"POST", "/v1/alarms", fmt.Sprintf(`{"label":"x","due_at":%q,"repeat":"daily","timezone":"Not/AZone"}`, time.Now().Add(time.Hour).Format(time.RFC3339)), 400},
	} {
		if w := call(c, tc.method, tc.path, tc.body, true); w.Code != tc.code {
			t.Fatal(tc, w.Code)
		}
	}
	if w := call(c, "POST", "/v1/timers", `{"duration_seconds":3}`, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := c.alarms.createTimer("x", time.Second)
			if e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	a, e := loadAlarms(c.alarms.path)
	if e != nil || len(a.values) != 8 {
		t.Fatal(a, e)
	}
}
func TestAlarmV02LegacyAndCorrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	b := []byte(`[{"id":"legacy","label":"legacy","due_at":"2020-01-01T00:00:00Z","acknowledged":false}]`)
	if e := os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
	s, e := loadAlarms(path)
	if e != nil || len(s.list("alarm", true)) != 1 {
		t.Fatal(s, e)
	}
	if e = os.WriteFile(path, []byte("null"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = loadAlarms(path); e == nil {
		t.Fatal("corrupt state accepted")
	}
}
