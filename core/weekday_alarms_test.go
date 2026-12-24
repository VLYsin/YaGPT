package main

import (
	"testing"
	"time"
)

func TestWeekdayMaskAndCalendar(t *testing.T) {
	for r, w := range map[string]uint8{"": 0, "daily": 127, "weekdays": 62, "weekends": 65, "weekly:mon,wed,fri": 42, "weekly:sun": 1} {
		got, ok := alarmWeekMask(r)
		if !ok || got != w {
			t.Fatalf("%s %d", r, got)
		}
	}
	for _, r := range []string{"weekly:", "weekly:mon,mon", "weekly:sun,mon", "weekly:fri,thu", "weekly:tues", " weekly:mon", "monthly", "weekly:mon,"} {
		if validAlarmRepeat(r) {
			t.Fatal(r)
		}
	}
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	parse := func(x string) time.Time {
		v, e := time.Parse(time.RFC3339, x)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	for _, tc := range []struct{ r, anchor, now, want string }{
		{"weekdays", "2026-03-27T06:30:00Z", "2026-03-27T06:31:00Z", "2026-03-30T05:30:00Z"},
		{"weekly:sun", "2026-03-22T01:30:00Z", "2026-03-22T01:30:00Z", "2026-04-05T00:30:00Z"},
		{"weekly:sun", "2026-10-18T00:30:00Z", "2026-10-18T00:30:00Z", "2026-10-25T00:30:00Z"},
		{"weekly:sun", "2026-10-25T00:30:00Z", "2026-10-25T00:31:00Z", "2026-11-01T01:30:00Z"},
		{"weekly:mon,fri", "2026-12-18T08:00:00Z", "2026-12-21T08:01:00Z", "2026-12-25T08:00:00Z"},
	} {
		v, ok := nextAlarmOccurrence(tc.r, parse(tc.anchor), parse(tc.now), loc)
		if !ok || !v.Equal(parse(tc.want)) {
			t.Fatalf("%s %v", tc, v)
		}
	}
	if validFirstOccurrence(parse("2026-12-20T08:00:00Z"), loc, "weekdays") {
		t.Fatal("Sunday allowed by weekdays")
	}
}

func TestWeekdaySnoozeReloadAndIdempotentACK(t *testing.T) {
	path := t.TempDir() + "/alarms.json"
	s, e := loadAlarms(path)
	if e != nil {
		t.Fatal(e)
	}
	friday := time.Date(2026, 12, 18, 22, 55, 0, 0, time.UTC)
	now := friday.Add(-time.Hour)
	s.now = func() time.Time { return now }
	if _, e := s.createAlarm("x", friday.AddDate(0, 0, 1), "weekdays", "UTC"); e == nil {
		t.Fatal("Saturday rejected")
	}
	v, e := s.createAlarm("x", friday, "weekdays", "UTC")
	if e != nil {
		t.Fatal(e)
	}
	now = friday
	z, p := s.change(v.ID, "snooze", &v.DueAt, 7200)
	if p != nil || z.ScheduledAt == nil {
		t.Fatal(z, p)
	}
	re, e := loadAlarms(path)
	if e != nil {
		t.Fatal(e)
	}
	now = z.DueAt
	re.now = func() time.Time { return now }
	a, p := re.change(v.ID, "ack", &z.DueAt, 0)
	if p != nil || !a.DueAt.Equal(friday.AddDate(0, 0, 3)) || a.ScheduledAt != nil {
		t.Fatal(a, p)
	}
	b, p := re.change(v.ID, "ack", &z.DueAt, 0)
	if p != nil || b.DueAt != a.DueAt {
		t.Fatal(b, p)
	}
	re, e = loadAlarms(path)
	if e != nil {
		t.Fatal(e)
	}
	re.now = func() time.Time { return now }
	if got := re.list("alarm", true); len(got) != 0 {
		t.Fatal(got)
	}
}
