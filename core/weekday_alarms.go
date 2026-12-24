package main

import (
	"strings"
	"time"
)

// Indexed by Go's Weekday (Sunday=0); canonical user order is ISO Mon..Sun.
var alarmWeekNames = [...]string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

func alarmWeekMask(repeat string) (uint8, bool) {
	switch repeat {
	case "":
		return 0, true
	case "daily":
		return 127, true
	case "weekdays":
		return 62, true
	case "weekends":
		return 65, true
	}
	if !strings.HasPrefix(repeat, "weekly:") || len(repeat) > 34 {
		return 0, false
	}
	values := strings.Split(strings.TrimPrefix(repeat, "weekly:"), ",")
	var mask uint8
	prev := 0
	for _, s := range values {
		n := 0
		for i := 1; i <= 7; i++ {
			if alarmWeekNames[i%7] == s {
				n = i
				break
			}
		}
		if n == 0 || n <= prev {
			return 0, false
		}
		prev = n
		mask |= 1 << uint(n%7)
	}
	return mask, true
}
func validAlarmRepeat(r string) bool { _, ok := alarmWeekMask(r); return ok }
func validFirstOccurrence(d time.Time, l *time.Location, repeat string) bool {
	mask, ok := alarmWeekMask(repeat)
	return ok && (mask == 0 || mask&(1<<uint(d.In(l).Weekday())) != 0)
}
func nextAlarmOccurrence(repeat string, scheduled, now time.Time, l *time.Location) (time.Time, bool) {
	mask, ok := alarmWeekMask(repeat)
	if !ok || mask == 0 || l == nil {
		return time.Time{}, false
	}
	a := scheduled.In(l)
	n := now.In(l)
	day := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
	min := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
	if day.Before(min) {
		day = min
	}
	// At least two weekly attempts; a DST gap can skip the first allowed day.
	for i := 0; i < 22; i++ {
		if mask&(1<<uint(day.Weekday())) != 0 {
			if t, ok := wallOccurrence(day, a, l); ok && t.After(now) {
				return t.UTC(), true
			}
		}
		day = day.AddDate(0, 0, 1)
	}
	return time.Time{}, false
}
