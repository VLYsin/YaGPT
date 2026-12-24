package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestSpokenAlarmGrammar(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Moscow")
	now := time.Date(2026, 12, 25, 11, 45, 0, 0, loc)
	cases := []struct{ v, clock, repeat string }{
		{"Поставь будильник в семь утра", "26 07:00", ""}, {"поставьте будильник на 7:30 по будням", "28 07:30", "weekdays"}, {"будильник завтра в семь часов двадцать пять минут вечера", "26 19:25", ""}, {"будильник на 00:01 по выходным", "26 00:01", "weekends"}, {"поставь будильник в тринадцать тридцать", "25 13:30", ""}, {"будильник завтра в двенадцать ночи", "26 00:00", ""}, {"будильник по пятницам в полдень", "25 12:00", "weekly:fri"},
	}
	for _, c := range cases {
		x, msg, ok := parseSpokenAlarm(c.v, now, loc)
		if !ok || msg != "" || x.due.In(loc).Format("02 15:04") != c.clock || x.repeat != c.repeat {
			t.Errorf("%s: %+v %q", c.v, x, msg)
		}
	}
	for _, v := range []string{"будильник на семь", "будильник в 7", "будильник на 31:70", "будильник завтра сегодня в 06:00", "будильник завтра в 06:00 по будням", "будильник на 10:00 сегодня", "будильник в семь утра вечером", "будильник на двадцать пять", "будильник в двенадцать вечера", "будильник в -3:00", "будильник в семь пять котов", "будильник на семь утра и удали таймер"} {
		x, msg, ok := parseSpokenAlarm(v, now, loc)
		if !ok || msg == "" || !x.due.IsZero() {
			t.Errorf("accepted %q", v)
		}
	}
	for _, v := range []string{"на 7:30", "отмени будильник", "что такое будильник", "который час"} {
		_, _, ok := parseSpokenAlarm(v, now, loc)
		if ok {
			t.Errorf("claimed %q", v)
		}
	}
}
func TestSpokenAlarmDSTAndPreview(t *testing.T) {
	l, _ := time.LoadLocation("Europe/Berlin")
	now := time.Date(2027, 3, 27, 19, 0, 0, 0, l)
	_, msg, ok := parseSpokenAlarm("будильник завтра на 02:30", now, l)
	if !ok || msg == "" {
		t.Fatal("DST gap")
	}
	s := testCore(t)
	s.alarms, _ = loadAlarms(filepath.Join(t.TempDir(), "alarms.json"))
	s.alarms.now = func() time.Time { return now }
	o, e, ok := s.spokenAlarmCommand("будильник в семь утра по будням", now, l, false)
	if e != nil || !ok || o.Executed || len(s.alarms.voiceActive("alarm", "", false)) != 0 {
		t.Fatal(o, e)
	}
	o, e, ok = s.spokenAlarmCommand("будильник в семь", now, l, true)
	if e != nil || !ok || o.Executed || len(s.alarms.voiceActive("alarm", "", false)) != 0 {
		t.Fatal(o, e)
	}
	o, e, ok = s.spokenAlarmCommand("будильник на 07:30 по будням", now, l, true)
	if e != nil || !ok || !o.Executed || o.Alarm.Repeat != "weekdays" {
		t.Fatal(o, e)
	}
}
