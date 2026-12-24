package main

import (
	"encoding/json"
	"testing"
	"time"
)

func TestLocalCommands(t *testing.T) {
	for _, c := range []struct {
		text string
		want time.Duration
	}{{"поставь таймер на 5 минут", 5 * time.Minute}, {"таймер на две минуты", 2 * time.Minute}, {"таймер на 15 секунд", 15 * time.Second}, {"таймер на 999999 часов", 0}, {"выключи свет", 0}} {
		d, ok := timerDuration(c.text)
		if d != c.want || ok != (c.want > 0) {
			t.Fatalf("%s: %v %v", c.text, d, ok)
		}
	}
	loc, _ := time.LoadLocation("Europe/Moscow")
	now := time.Date(2026, 12, 22, 18, 0, 0, 0, loc)
	d, ok := parseAlarmClock("поставь будильник на 07:30", now, loc)
	if !ok || d.Day() != 23 || d.Hour() != 7 {
		t.Fatal(d, ok)
	}
}
func TestLocalCommandPreview(t *testing.T) {
	c := testCore(t)
	w := call(c, "POST", "/v1/commands", `{"text":"поставь таймер на 2 минуты"}`, true)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var result localCommand
	if json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Intent != "timer" || result.Executed || len(c.alarms.values) != 0 {
		t.Fatal(result)
	}
	w = call(c, "POST", "/v1/commands", `{"text":"поставь таймер на 2 минуты","execute":true}`, true)
	if w.Code != 200 || len(c.alarms.values) != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
}
