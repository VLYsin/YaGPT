package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var rvRel = regexp.MustCompile("(?i)^напомни (.+) через ([0-9]{1,4}) (минуту|минуты|минут|час|часа|часов)$")
var rvTomorrow = regexp.MustCompile("(?i)^напомни завтра в ([0-9]{1,2}):([0-9]{2}) (.+)$")

func (s *core) reminderVoiceCommand(ctx context.Context, m http.Handler, text, zone string, execute bool) (localCommand, bool) {
	text = strings.Join(strings.Fields(text), " ")
	lower := strings.ToLower(text)
	cancel := strings.HasPrefix(lower, "отмени напоминание ")
	list := lower == "покажи напоминания"
	if !list && !cancel && !strings.HasPrefix(lower, "напомни ") {
		return localCommand{}, false
	}
	out := localCommand{Intent: "reminder", Text: "Не удалось выполнить команду напоминания."}
	if s.device == nil || !deviceIDPattern.MatchString(s.device.snapshot().ID) {
		return out, true
	}
	device := s.device.snapshot().ID
	call := func(method, path string, data any, dst any) bool {
		b, _ := json.Marshal(data)
		r := httptest.NewRequest(method, path, bytes.NewReader(b)).WithContext(ctx)
		r.Header.Set("Authorization", "Bearer "+s.token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		return w.Code >= 200 && w.Code < 300 && (dst == nil || json.Unmarshal(w.Body.Bytes(), dst) == nil)
	}
	if list || cancel {
		var rs struct{ Items []reminder }
		if !call("GET", "/v1/reminders", nil, &rs) {
			return out, true
		}
		names := []string{}
		matches := []string{}
		for _, r := range rs.Items {
			if r.Device != device || r.State != "scheduled" {
				continue
			}
			names = append(names, r.Text)
			if cancel {
				label := strings.TrimSpace(text[len("отмени напоминание "):])
				if strings.EqualFold(label, r.Text) || label == r.ID {
					matches = append(matches, r.ID)
				}
			}
		}
		if list {
			out.Text = "Нет активных напоминаний."
			if len(names) > 0 {
				out.Text = strings.Join(names, "; ")
			}
			return out, true
		}
		if len(matches) != 1 || !jobHex(matches[0]) {
			out.Text = "Укажите точное уникальное название или ID напоминания."
			return out, true
		}
		out.Text = "Можно отменить напоминание."
		if execute {
			out.Executed = call("DELETE", "/v1/reminders/"+matches[0], nil, nil)
			if out.Executed {
				out.Text = "Напоминание отменено."
			} else {
				out.Text = "Не удалось отменить напоминание."
			}
		}
		return out, true
	}
	if zone == "" {
		zone = "UTC"
	}
	loc, ok := alarmLocation(zone)
	if !ok {
		return out, true
	}
	now := time.Now()
	var due time.Time
	var label string
	if a := rvRel.FindStringSubmatch(text); a != nil {
		n, _ := strconv.Atoi(a[2])
		if n < 1 {
			return out, true
		}
		unit := time.Minute
		if strings.HasPrefix(strings.ToLower(a[3]), "час") {
			unit = time.Hour
		}
		due = now.Add(time.Duration(n) * unit)
		label = a[1]
	} else if a := rvTomorrow.FindStringSubmatch(text); a != nil {
		h, _ := strconv.Atoi(a[1])
		min, _ := strconv.Atoi(a[2])
		if h > 23 || min > 59 {
			return out, true
		}
		y, mo, d := now.In(loc).Date()
		due, ok = wallOccurrence(time.Date(y, mo, d+1, 0, 0, 0, 0, time.UTC), time.Date(y, mo, d, h, min, 0, 0, time.UTC), loc)
		if !ok {
			return out, true
		}
		label = a[3]
	} else {
		return out, true
	}
	p := reminderInput{Text: label, Due: due, Timezone: zone, Repeat: "once"}
	if !p.valid() {
		return out, true
	}
	out.Text = fmt.Sprintf("Напоминание на %s: %s", due.In(loc).Format("02.01 15:04"), label)
	if execute {
		out.Executed = call("POST", "/v1/reminders", p, nil)
		if !out.Executed {
			out.Text = "Не удалось создать напоминание."
		}
	}
	return out, true
}
