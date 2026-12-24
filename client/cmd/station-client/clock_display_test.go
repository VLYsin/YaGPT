package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestClockBrightnessNightWindow(t *testing.T) {
	day := time.Date(2026, 12, 24, 15, 0, 0, 0, time.FixedZone("MSK", 3*3600))
	if got := clockBrightnessFor(day, "Europe/Moscow", "22:00", "07:00", 54, 25, true); got != 54 {
		t.Fatal(got)
	}
	night := time.Date(2026, 12, 24, 23, 0, 0, 0, time.FixedZone("MSK", 3*3600))
	if got := clockBrightnessFor(night, "Europe/Moscow", "22:00", "07:00", 54, 25, true); got != 25 {
		t.Fatal(got)
	}
	morning := time.Date(2026, 12, 24, 6, 59, 0, 0, time.FixedZone("MSK", 3*3600))
	if got := clockBrightnessFor(morning, "Europe/Moscow", "22:00", "07:00", 54, 25, true); got != 25 {
		t.Fatal(got)
	}
	if got := clockBrightnessFor(night, "Europe/Moscow", "22:00", "07:00", 54, 25, false); got != 54 {
		t.Fatal(got)
	}
	if got := clockBrightnessFor(night, "Europe/Moscow", "23:00", "06:00", 54, 20, true); got != 20 {
		t.Fatal(got)
	}
}

func TestTimerCountdownFormat(t *testing.T) {
	cases := map[int64]string{299: "0459", 3599: "5959", 3600: "0100", 7199: "0159", 0: "0000", 59: "0059"}
	for sec, want := range cases {
		if got := formatCountdown(sec); got != want {
			t.Fatalf("%d -> %s want %s", sec, got, want)
		}
	}
	dir := t.TempDir()
	due := time.Now().Add(299 * time.Second).UTC()
	a := alarmCache{Alarms: []scheduledAlarm{{ID: "t1", Kind: "timer", DueAt: due.Format(time.RFC3339Nano)}}}
	b, _ := json.Marshal(a)
	if e := os.WriteFile(filepath.Join(dir, "alarms-cache.json"), b, 0600); e != nil {
		t.Fatal(e)
	}
	got, ok := activeTimerText(dir, time.Now())
	if !ok || got != "0459" && got != "0458" {
		t.Fatalf("timer text %q ok=%v", got, ok)
	}
}
