package main

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type localCommand struct {
	Intent   string         `json:"intent"`
	Text     string         `json:"text"`
	Executed bool           `json:"executed"`
	Alarm    *alarm         `json:"alarm,omitempty"`
	Action   map[string]any `json:"action,omitempty"`
}

var clockAlarmCommand = regexp.MustCompile(`^(?:поставь |установи )?будильник(?: на)? ([0-9]{1,2})[:.]([0-9]{2})$`)
var musicCommand = regexp.MustCompile(`^(?:включи|найди|поставь) (?:музыку|песню|трек) (.+)$`)

func normalizeCommand(s string) string {
	return strings.Trim(strings.ToLower(strings.Join(strings.Fields(s), " ")), " .!?")
}
func timerDuration(s string) (time.Duration, bool) {
	m := timerRequest.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	return spokenDuration(m[1])
}
func parseAlarmClock(s string, now time.Time, loc *time.Location) (time.Time, bool) {
	m := clockAlarmCommand.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, false
	}
	h, _ := strconv.Atoi(m[1])
	minute, _ := strconv.Atoi(m[2])
	if h > 23 || minute > 59 {
		return time.Time{}, false
	}
	local := now.In(loc)
	y, mo, d := local.Date()
	due := time.Date(y, mo, d, h, minute, 0, 0, loc)
	if !due.After(now) {
		due = time.Date(y, mo, d+1, h, minute, 0, 0, loc)
	}
	// DST gaps can normalize to a different wall clock; ask for an explicit valid time instead.
	if due.Hour() != h || due.Minute() != minute {
		return time.Time{}, false
	}
	return due, true
}
func (s *core) registerCommands(m *http.ServeMux) {
	m.HandleFunc("POST /v1/commands", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Occurrence *voiceOccurrence `json:"occurrence,omitempty"`
			Text       string           `json:"text"`
			Timezone   string           `json:"timezone,omitempty"`
			Execute    bool             `json:"execute,omitempty"`
		}
		if !decode(w, r, &q) {
			return
		}
		if !textOK(q.Text, 300) || len(q.Timezone) > 100 {
			fail(w, 400, "invalid_command", "Text is required, maximum 300 characters")
			return
		}
		loc := time.UTC
		if q.Timezone != "" {
			var valid bool
			loc, valid = alarmLocation(q.Timezone)
			if !valid {
				fail(w, 400, "invalid_timezone", "Use an IANA timezone such as Europe/Moscow")
				return
			}
		}
		v := normalizeCommand(q.Text)
		if q.Occurrence != nil && (!manageSkill.MatchString(v) || !q.Execute || q.Occurrence.DueAt.IsZero() || len(q.Occurrence.ID) != 32) {
			fail(w, 400, "invalid_occurrence", "Occurrence requires an exact id, due_at and execute=true for cancel or snooze")
			return
		}
		now := s.alarms.now()
		if out, p, ok := s.voiceSkill(v, now, loc, q.Execute, q.Occurrence); ok {
			if p != nil {
				p.write(w)
			} else {
				respond(w, 200, out)
			}
			return
		}
		if day, ok := parseWeatherIntent(v); ok {
			respond(w, 200, localCommand{Intent: "weather", Text: "Запрос прогноза по сохранённому месту.", Action: map[string]any{"method": "GET", "path": "/v1/weather", "day": day}})
			return
		}
		switch v {
		case "который час", "который сейчас час", "который сейчас-час", "сколько времени", "какое сейчас время", "время", "time":
			respond(w, 200, localCommand{Intent: "time", Text: "Сейчас " + now.In(loc).Format("15:04") + " (" + loc.String() + ")."})
			return
		case "погода", "какая погода", "какая сейчас погода", "погода сегодня", "weather":
			respond(w, 200, localCommand{Intent: "weather", Text: "Для актуальной погоды используйте сохранённое местоположение.", Action: map[string]any{"method": "GET", "path": "/v1/weather"}})
			return
		}
		timerText, label, _ := strings.Cut(v, " с названием ")
		if label == "" {
			label = "Голосовой таймер"
		}
		if d, ok := timerDuration(timerText); ok && textOK(label, 120) {
			out := localCommand{Intent: "timer", Text: fmt.Sprintf("Таймер на %d секунд.", int64(d/time.Second)), Action: map[string]any{"method": "POST", "path": "/v1/timers", "body": map[string]any{"duration_seconds": int64(d / time.Second), "label": label}}}
			if q.Execute {
				a, e := s.alarms.createTimer(label, d)
				if e != nil {
					writeCommandAlarmError(w, e)
					return
				}
				out.Alarm = &a
				out.Executed = true
				out.Text = "Таймер запущен."
			}
			respond(w, 200, out)
			return
		}
		if out, e, ok := s.spokenAlarmCommand(v, now, loc, q.Execute); ok {
			if e != nil {
				writeCommandAlarmError(w, e)
			} else {
				respond(w, 200, out)
			}
			return
		}
		if due, ok := parseAlarmClock(v, now, loc); ok {
			out := localCommand{Intent: "alarm", Text: "Будильник на " + due.Format("02.01 15:04") + ".", Action: map[string]any{"method": "POST", "path": "/v1/alarms", "body": map[string]any{"label": "Голосовой будильник", "due_at": due.UTC().Format(time.RFC3339), "timezone": loc.String()}}}
			if q.Execute {
				a, e := s.alarms.createAlarm("Голосовой будильник", due, "", loc.String())
				if e != nil {
					writeCommandAlarmError(w, e)
					return
				}
				out.Alarm = &a
				out.Executed = true
				out.Text = "Будильник установлен на " + due.Format("02.01 15:04") + "."
			}
			respond(w, 200, out)
			return
		}
		if out, ok := s.mediaTransportVoice(r.Context(), m, q.Text, q.Execute); ok {
			respond(w, 200, out)
			return
		}
		if out, ok := s.queueVoiceCommand(r.Context(), m, q.Text, q.Execute); ok {
			respond(w, 200, out)
			return
		}
		if out, ok := s.mediaVoiceCommand(r.Context(), m, q.Text, q.Execute); ok {
			respond(w, 200, out)
			return
		}
		if match := musicCommand.FindStringSubmatch(v); match != nil {
			u := "https://open.spotify.com/search/" + url.PathEscape(match[1])
			respond(w, 200, localCommand{Intent: "music", Text: "Поиск в Spotify. Воспроизведение на станции пока не подключено.", Action: map[string]any{"url": u, "confirmation_required": true}})
			return
		}
		if s.noteStore != nil {
			if out, ok := s.noteStore.noteCommand(q.Text, q.Execute); ok {
				respond(w, 200, out)
				return
			}
		}
		if out, ok := s.reminderVoiceCommand(r.Context(), m, q.Text, loc.String(), q.Execute); ok {
			respond(w, 200, out)
			return
		}
		if out, ok := s.haReadVoice(r.Context(), m, q.Text, q.Execute); ok {
			respond(w, 200, out)
			return
		}
		if out, ok := s.haVoiceCommand(r.Context(), m, q.Text, q.Execute); ok {
			respond(w, 200, out)
			return
		}
		if s.calendar != nil {
			if out, ok := s.calendar.voice(q.Text, now, loc, q.Execute); ok {
				respond(w, 200, out)
				return
			}
		}
		if out, ok := s.newsVoiceCommand(r.Context(), m, q.Text, q.Execute); ok {
			respond(w, 200, out)
			return
		}
		if out, ok := s.utilityVoiceCommand(v, now, loc, s.weatherCache); ok {
			respond(w, 200, out)
			return
		}
		respond(w, 200, localCommand{Intent: "unknown", Text: "Локальная команда не распознана. Выберите модель для обычного вопроса."})
	}))
}

func writeCommandAlarmError(w http.ResponseWriter, e error) {
	if p, ok := e.(*alarmProblem); ok {
		p.write(w)
		return
	}
	fail(w, 500, "storage_failed", "Не удалось сохранить команду")
}
