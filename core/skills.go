package main

import (
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// All grammars consume the entire utterance; never run text as a command.
var timerRequest = regexp.MustCompile("^(?:(?:поставь|поставьте|установи|установите|запусти|запустите|включи|включите) )?таймер(?: на)? (.+)$")
var words = map[string]int{
	"ноль": 0, "один": 1, "одна": 1, "одну": 1, "два": 2, "две": 2, "три": 3, "четыре": 4, "пять": 5, "шесть": 6, "семь": 7, "восемь": 8, "девять": 9,
	"десять": 10, "одиннадцать": 11, "двенадцать": 12, "тринадцать": 13, "четырнадцать": 14, "пятнадцать": 15, "шестнадцать": 16, "семнадцать": 17, "восемнадцать": 18, "девятнадцать": 19,
	"двадцать": 20, "тридцать": 30, "сорок": 40, "пятьдесят": 50, "шестьдесят": 60, "семьдесят": 70, "восемьдесят": 80, "девяносто": 90,
	"сто": 100, "двести": 200, "триста": 300, "четыреста": 400, "пятьсот": 500, "шестьсот": 600, "семьсот": 700, "восемьсот": 800, "девятьсот": 900,
}

func spokenInt(s string) (int, bool) {
	fs := strings.Fields(s)
	if len(fs) == 0 || len(fs) > 3 {
		return 0, false
	}
	if len(fs) == 1 {
		t := fs[0]
		if len(t) <= 8 && strings.Trim(t, "0123456789") == "" {
			n, e := strconv.Atoi(t)
			return n, e == nil
		}
	}
	n, rank := 0, 4
	for _, f := range fs {
		k, ok := words[f]
		if !ok || (k == 0 && len(fs) > 1) {
			return 0, false
		}
		r := 1
		if k >= 100 {
			r = 3
		} else if k >= 20 {
			r = 2
		}
		if r >= rank || (k >= 10 && k < 20 && rank == 2) {
			return 0, false
		}
		rank = r
		n += k
	}
	return n, true
}

var scale = map[string]int{"день": 86400, "дня": 86400, "дней": 86400, "сутки": 86400, "час": 3600, "часа": 3600, "часов": 3600, "минута": 60, "минуту": 60, "минуты": 60, "минут": 60, "секунда": 1, "секунду": 1, "секунды": 1, "секунд": 1}

func spokenDuration(s string) (time.Duration, bool) {
	s = strings.NewReplacer("полчаса", "тридцать минут", "полторы минуты", "девяносто секунд", "полтора часа", "девяносто минут", "четверть часа", "пятнадцать минут").Replace(s)
	fs := strings.Fields(s)
	total, prev := int64(0), 100000
	for len(fs) > 0 {
		i := 0
		for i < len(fs) && scale[fs[i]] == 0 {
			i++
		}
		if i == len(fs) {
			return 0, false
		}
		unit := scale[fs[i]]
		if unit >= prev {
			return 0, false
		}
		prev = unit
		n := 1
		if i != 0 {
			var ok bool
			n, ok = spokenInt(strings.Join(fs[:i], " "))
			if !ok {
				return 0, false
			}
		} else {
			switch fs[i] {
			case "час", "минуту", "минута", "секунда", "секунду", "день", "сутки":
			default:
				return 0, false
			}
		}
		total += int64(n) * int64(unit)
		if total > timerLimitSeconds {
			return 0, false
		}
		fs = fs[i+1:]
		if len(fs) > 0 && fs[0] == "и" {
			fs = fs[1:]
			if len(fs) == 0 {
				return 0, false
			}
		}
	}
	return time.Duration(total) * time.Second, total > 0
}

var week = [7]string{"воскресенье", "понедельник", "вторник", "среда", "четверг", "пятница", "суббота"}
var months = [13]string{"", "января", "февраля", "марта", "апреля", "мая", "июня", "июля", "августа", "сентября", "октября", "ноября", "декабря"}
var dateSkill = regexp.MustCompile("^(?:дата|день недели|какая (?:сегодня |завтра )?дата|какое (?:сегодня |завтра )?число|какой (?:сегодня |завтра )?день(?: недели)?)(?: сегодня| завтра)?$")
var volumeSkill = regexp.MustCompile("^(?:(?:установи|поставь|выставь) )?громкость(?: на)? (.+?)(?: процентов| процента| процент|%)?$")
var relativeVolumeSkill = regexp.MustCompile("^(погромче|потише|громче|тише|прибавь громкость|убавь громкость|увеличь громкость|уменьши громкость)(?: на (.+?)(?: процентов| процента| процент|%)?)?$")
var calcSkill = regexp.MustCompile("^(?:сколько (?:будет|получится)|посчитай|вычисли) (.+?) (плюс|минус|умножить на|разделить на|поделить на|[+*/-]) (.+)$")
var manageSkill = regexp.MustCompile("^(отмени|отложи|удали|выключи) (таймер|будильник)(?: (.+))?$")

type voiceOccurrence struct {
	ID    string    `json:"id"`
	DueAt time.Time `json:"due_at"`
}

func (s *core) voiceSkill(v string, now time.Time, loc *time.Location, execute bool, expected *voiceOccurrence) (localCommand, *alarmProblem, bool) {
	out := localCommand{}
	if dateSkill.MatchString(v) {
		d := now.In(loc)
		prefix := "Сегодня"
		if strings.Contains(v, "завтра") {
			d = d.AddDate(0, 0, 1)
			prefix = "Завтра"
		}
		out.Intent = "date"
		out.Text = fmt.Sprintf("%s %s, %d %s %d года.", prefix, week[d.Weekday()], d.Day(), months[d.Month()], d.Year())
		return out, nil, true
	}
	switch v {
	case "какая сегодня погода", "какая погода сегодня", "погода сейчас", "покажи погоду", "скажи погоду", "сколько градусов на улице":
		return localCommand{Intent: "weather", Text: "Проверяю погоду для сохранённого местоположения.", Action: map[string]any{"method": "GET", "path": "/v1/weather"}}, nil, true
	}
	op := ""
	switch v {
	case "останови музыку", "выключи музыку", "останови воспроизведение", "стоп":
		op = "playback_stop"
	case "поставь на паузу", "пауза", "приостанови музыку":
		op = "playback_pause"
	case "какая громкость", "какая сейчас громкость", "уровень громкости":
		op = "volume_get"
	case "статус станции", "состояние станции":
		op = "status"
	}
	if m := relativeVolumeSkill.FindStringSubmatch(v); m != nil {
		delta := 10
		if m[2] != "" {
			n, ok := spokenInt(m[2])
			if !ok || n < 5 || n > 20 {
				return localCommand{Intent: "device_action", Text: "Укажите изменение громкости от пяти до двадцати процентов."}, nil, true
			}
			delta = n
		}
		op = "volume_up"
		switch m[1] {
		case "потише", "тише", "убавь громкость", "уменьши громкость":
			op = "volume_down"
		}
		out.Action = map[string]any{"value": delta}
	}
	if m := volumeSkill.FindStringSubmatch(v); m != nil {
		if n, ok := spokenInt(m[1]); ok && n <= 100 {
			op = "volume_set"
			out.Action = map[string]any{"value": n}
		}
	}
	if op != "" {
		if out.Action == nil {
			out.Action = map[string]any{}
		}
		out.Action["type"] = "device"
		out.Action["operation"] = op
		out.Intent = "device_action"
		out.Text = "Команда подготовлена для устройства."
		return out, nil, true
	}
	if m := calcSkill.FindStringSubmatch(v); m != nil {
		a, ok := spokenInt(m[1])
		b, ok2 := spokenInt(m[3])
		if !ok || !ok2 || a > 999999 || b > 999999 {
			return out, nil, false
		}
		out.Intent = "calculator"
		var ans string
		switch m[2] {
		case "плюс", "+":
			ans = strconv.Itoa(a + b)
		case "минус", "-":
			ans = strconv.Itoa(a - b)
		case "умножить на", "*":
			ans = strconv.FormatInt(int64(a)*int64(b), 10)
		default:
			if b == 0 {
				out.Text = "На ноль делить нельзя."
				return out, nil, true
			}
			ans = strings.ReplaceAll(strconv.FormatFloat(float64(a)/float64(b), 'f', 6, 64), ".", ",")
			ans = strings.TrimRight(strings.TrimRight(ans, "0"), ",")
		}
		out.Text = "Ответ: " + ans + "."
		return out, nil, true
	}
	kind := ""
	switch v {
	case "таймеры", "мои таймеры", "список таймеров", "какие таймеры", "покажи таймеры":
		kind = "timer"
	case "будильники", "мои будильники", "список будильников", "какие будильники", "покажи будильники":
		kind = "alarm"
	}
	if kind != "" {
		rows := s.alarms.voiceActive(kind, "", false)
		out.Intent = kind + "_list"
		out.Action = map[string]any{"count": len(rows)}
		if len(rows) == 0 {
			out.Text = "Активных записей нет."
		} else {
			var labels []string
			for _, r := range rows[:min(5, len(rows))] {
				labels = append(labels, r.Label+" в "+r.DueAt.In(loc).Format("02.01 15:04"))
			}
			out.Text = fmt.Sprintf("Активных записей: %d. %s.", len(rows), strings.Join(labels, "; "))
		}
		return out, nil, true
	}
	m := manageSkill.FindStringSubmatch(v)
	if m == nil {
		return out, nil, false
	}
	kind = "timer"
	if m[2] == "будильник" {
		kind = "alarm"
	}
	snooze := m[1] == "отложи"
	if snooze && kind != "alarm" {
		return out, nil, false
	}
	query := m[3]
	seconds := int64(300)
	if snooze {
		q, ds, ok := strings.Cut(" "+query, " на ")
		if ok {
			d, valid := spokenDuration(ds)
			if !valid || d > 24*time.Hour {
				return localCommand{Intent: "alarm_snooze", Text: "Укажите время от одной секунды до суток."}, nil, true
			}
			query = strings.TrimSpace(q)
			seconds = int64(d / time.Second)
		}
	}
	query = strings.TrimPrefix(query, "с названием ")
	rows := s.alarms.voiceActive(kind, query, snooze)
	out.Intent = kind + "_cancel"
	if snooze {
		out.Intent = "alarm_snooze"
	}
	if expected != nil && (len(rows) != 1 || rows[0].ID != expected.ID || !rows[0].DueAt.Equal(expected.DueAt)) {
		return out, &alarmProblem{409, "stale_occurrence", "Preview no longer identifies this occurrence"}, true
	}
	if len(rows) != 1 {
		if len(rows) == 0 {
			out.Text = "Подходящих активных записей нет."
		} else {
			out.Text = "Нашлось несколько записей. Укажите точное название или идентификатор."
		}
		return out, nil, true
	}
	a := rows[0]
	out.Alarm = &a
	out.Action = map[string]any{"id": a.ID, "due_at": a.DueAt}
	if snooze {
		out.Action["seconds"] = seconds
		out.Text = "Отложить: " + a.Label + "."
	} else {
		out.Text = "Отменить: " + a.Label + "."
	}
	if execute {
		var err *alarmProblem
		if snooze {
			a, err = s.alarms.change(a.ID, "snooze", &a.DueAt, int(seconds))
		} else {
			err = s.alarms.voiceCancel(a)
		}
		if err != nil {
			return out, err, true
		}
		out.Executed = true
		out.Alarm = &a
		if snooze {
			out.Text = "Будильник отложен до " + a.DueAt.In(loc).Format("15:04") + "."
		} else {
			out.Text = "Отменено: " + a.Label + "."
		}
	}
	return out, nil, true
}
func (s *alarmStore) voiceActive(kind, query string, due bool) []alarm {
	rows := s.list(kind, due)
	out := rows[:0]
	for _, v := range rows {
		if !v.Acknowledged && (query == "" || query == v.ID || query == normalizeCommand(v.Label)) {
			out = append(out, v)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].DueAt.Before(out[j].DueAt) })
	return out
}

// Cancel this occurrence atomically. Repeated alarms must keep their schedule.
func (s *alarmStore) voiceCancel(expected alarm) *alarmProblem {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, a := range s.values {
		if a.ID != expected.ID {
			continue
		}
		if a.Acknowledged || !expected.DueAt.Equal(a.DueAt) {
			break
		}
		next := append([]alarm(nil), s.values...)
		if a.Repeat == "daily" {
			loc, ok := alarmLocation(a.Timezone)
			if !ok {
				return alarmStorageProblem()
			}
			base := a.DueAt
			if a.ScheduledAt != nil {
				base = *a.ScheduledAt
			}
			at, ok := nextDaily(base, maxTime(s.now(), a.DueAt), loc)
			if !ok {
				return alarmStorageProblem()
			}
			a.LastDue = &expected.DueAt
			a.LastAction = "skip"
			a.ScheduledAt = nil
			a.DueAt = at
			next[i] = a
		} else {
			next = append(next[:i], next[i+1:]...)
		}
		if s.save(next) != nil {
			return alarmStorageProblem()
		}
		return nil
	}
	return &alarmProblem{http.StatusConflict, "stale_occurrence", "This occurrence is no longer current"}
}
func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
