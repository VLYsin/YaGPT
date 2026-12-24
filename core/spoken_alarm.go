package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var spokenAlarmStart = regexp.MustCompile(`^(?:(?:поставь|поставьте|установи|установите|заведи|заведите) )?будильник(?: (.*))?$`)
var writtenAlarmTime = regexp.MustCompile(`^([0-9]{1,2})[:.]([0-9]{2})$`)
var clockHourUnit = regexp.MustCompile(` (?:часа|часов|час)(?: |$)`)

type spokenAlarmSpec struct {
	due    time.Time
	repeat string
}

func alarmClockParts(s string) (int, int, bool, bool) {
	if m := writtenAlarmTime.FindStringSubmatch(s); m != nil {
		h, _ := strconv.Atoi(m[1])
		n, _ := strconv.Atoi(m[2])
		return h, n, true, h < 24 && n < 60
	}
	if s == "полдень" {
		return 12, 0, true, true
	}
	if s == "полночь" {
		return 0, 0, true, true
	}
	for _, u := range []string{" минут", " минуты", " минуту", " минута"} {
		if strings.HasSuffix(s, u) {
			s = strings.TrimSuffix(s, u)
			break
		}
	}
	if ix := clockHourUnit.FindStringIndex(s); ix != nil {
		h, ok := spokenInt(s[:ix[0]])
		n := 0
		var mk bool
		if t := s[ix[1]:]; t != "" {
			n, mk = spokenInt(t)
			if !mk {
				return 0, 0, false, false
			}
		}
		return h, n, false, ok && h < 24 && n < 60
	}
	if h, ok := spokenInt(s); ok {
		return h, 0, false, h < 24
	}
	fs := strings.Fields(s)
	h, n := 0, 0
	found := 0
	for i := 1; i < len(fs); i++ {
		a, ok := spokenInt(strings.Join(fs[:i], " "))
		b, bok := spokenInt(strings.Join(fs[i:], " "))
		if ok && bok && a < 24 && b < 60 {
			h, n = a, b
			found++
		}
	}
	return h, n, false, found == 1
}
func parseSpokenAlarm(text string, now time.Time, loc *time.Location) (spec spokenAlarmSpec, why string, handled bool) {
	v := normalizeCommand(text)
	m := spokenAlarmStart.FindStringSubmatch(v)
	if m == nil {
		return spec, "", false
	}
	bad := "Уточните время будильника, например: «завтра в семь утра» или «на 19:30 по будням»."
	if loc == nil {
		return spec, bad, true
	}
	s := " " + m[1] + " "
	// Consume exact whole modifiers once; duplicate or contradictory modifiers are rejected.
	take := func(keys []string) (string, bool) {
		got := ""
		for _, k := range keys {
			needle := " " + k + " "
			for strings.Contains(s, needle) {
				if got != "" {
					return "", false
				}
				got = k
				s = strings.Replace(s, needle, " ", 1)
			}
		}
		return got, true
	}
	day, ok := take([]string{"сегодня", "завтра", "послезавтра"})
	if !ok {
		return spec, bad, true
	}
	rep, ok := take([]string{"по будням", "по выходным", "каждый день", "ежедневно", "по понедельникам", "по вторникам", "по средам", "по четвергам", "по пятницам", "по субботам", "по воскресеньям"})
	if !ok {
		return spec, bad, true
	}
	repeat := map[string]string{"по будням": "weekdays", "по выходным": "weekends", "каждый день": "daily", "ежедневно": "daily", "по понедельникам": "weekly:mon", "по вторникам": "weekly:tue", "по средам": "weekly:wed", "по четвергам": "weekly:thu", "по пятницам": "weekly:fri", "по субботам": "weekly:sat", "по воскресеньям": "weekly:sun"}[rep]
	period, ok := take([]string{"утра", "утром", "дня", "днем", "днём", "вечера", "вечером", "ночи", "ночью"})
	if !ok {
		return spec, bad, true
	}
	s = strings.Join(strings.Fields(s), " ")
	for _, p := range []string{"на ", "в "} {
		if strings.HasPrefix(s, p) {
			s = strings.TrimPrefix(s, p)
			break
		}
	}
	h, n, explicit, ok := alarmClockParts(s)
	if !ok {
		return spec, bad, true
	}
	if period == "" && !explicit && h >= 1 && h <= 12 {
		return spec, "Вы имеете в виду утро или вечер? Назовите время с частью суток или в формате 19:00.", true
	}
	if period != "" {
		if h > 12 || (s == "полночь" || s == "полдень") {
			return spec, bad, true
		}
		switch period {
		case "утра", "утром":
			if h < 1 || h > 11 {
				return spec, bad, true
			}
		case "ночи", "ночью":
			if h > 5 && h != 12 {
				return spec, bad, true
			}
			h %= 12
		case "вечера", "вечером":
			if h < 1 || h > 11 {
				return spec, bad, true
			}
			h += 12
		case "дня", "днем", "днём":
			if h == 0 {
				return spec, bad, true
			}
			h = h%12 + 12
		}
	}
	local := now.In(loc)
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	if day == "завтра" {
		start = start.AddDate(0, 0, 1)
	} else if day == "послезавтра" {
		start = start.AddDate(0, 0, 2)
	}
	anchor := time.Date(2000, 1, 1, h, n, 0, 0, time.UTC)
	limit := 15
	if day != "" {
		limit = 1
	}
	for i := 0; i < limit; i++ {
		d := start.AddDate(0, 0, i)
		t, ok := wallOccurrence(d, anchor, loc)
		if !ok {
			if day != "" || repeat == "" {
				return spec, "В выбранную дату такого местного времени нет. Назовите другое время.", true
			}
			continue
		}
		if !validFirstOccurrence(t, loc, repeat) || !t.After(now) {
			continue
		}
		return spokenAlarmSpec{t, repeat}, "", true
	}
	return spec, "Указанная дата уже прошла или не входит в выбранные дни повтора.", true
}

// Only execution=true mutates the existing household alarm store.
func (s *core) spokenAlarmCommand(v string, now time.Time, loc *time.Location, execute bool) (localCommand, error, bool) {
	spec, msg, ok := parseSpokenAlarm(v, now, loc)
	if !ok {
		return localCommand{}, nil, false
	}
	out := localCommand{Intent: "alarm", Text: msg}
	if msg != "" {
		return out, nil, true
	}
	label := "Голосовой будильник"
	body := map[string]any{"label": label, "due_at": spec.due.UTC().Format(time.RFC3339), "timezone": loc.String()}
	if spec.repeat != "" {
		body["repeat"] = spec.repeat
	}
	out.Action = map[string]any{"method": "POST", "path": "/v1/alarms", "body": body}
	out.Text = fmt.Sprintf("Будильник на %s.", spec.due.In(loc).Format("02.01 15:04"))
	if execute {
		a, e := s.alarms.createAlarm(label, spec.due, spec.repeat, loc.String())
		if e != nil {
			return out, e, true
		}
		out.Alarm = &a
		out.Executed = true
		out.Text = "Установлен будильник на " + spec.due.In(loc).Format("02.01 15:04") + "."
	}
	return out, nil, true
}
