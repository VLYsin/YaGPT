package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // slim containers need an IANA fallback for recurring alarms.
)

const alarmFileLimit = 1 << 20
const alarmCountLimit = 1000
const timerLimitSeconds = 365 * 24 * 60 * 60

type alarm struct {
	ID           string    `json:"id"`
	Label        string    `json:"label"`
	DueAt        time.Time `json:"due_at"`
	Acknowledged bool      `json:"acknowledged"`
	Kind         string    `json:"kind,omitempty"`
	Repeat       string    `json:"repeat,omitempty"`
	Timezone     string    `json:"timezone,omitempty"`
	// The original daily occurrence survives snooze, including across midnight.
	ScheduledAt            *time.Time `json:"scheduled_at,omitempty"`
	LastDue                *time.Time `json:"last_due,omitempty"`
	LastAction             string     `json:"last_action,omitempty"`
	Paused                 bool       `json:"paused,omitempty"`
	PausedRemainingSeconds int64      `json:"paused_remaining_seconds,omitempty"`
}
type alarmStore struct {
	mu     sync.RWMutex
	path   string
	values []alarm
	now    func() time.Time
}

func loadAlarms(path string) (*alarmStore, error) {
	s := &alarmStore{path: path, values: []alarm{}, now: time.Now}
	b, e := readLocalState(path, alarmFileLimit, 0)
	if os.IsNotExist(e) {
		return s, nil
	}
	if e != nil {
		return nil, e
	}
	if json.Unmarshal(b, &s.values) != nil || s.values == nil || len(s.values) > alarmCountLimit {
		return nil, errors.New("invalid alarm state")
	}
	seen := make(map[string]bool, len(s.values))
	for i := range s.values {
		v := &s.values[i]
		if v.Kind == "" {
			v.Kind = "alarm"
		}
		if v.ID == "" || seen[v.ID] || v.DueAt.IsZero() || !textOK(v.Label, 120) || (v.Kind != "alarm" && v.Kind != "timer") || !validAlarmRepeat(v.Repeat) {
			return nil, errors.New("invalid alarm entry")
		}
		seen[v.ID] = true
		if v.Repeat != "" {
			if v.Kind != "alarm" {
				return nil, errors.New("timer cannot repeat")
			}
			if _, ok := alarmLocation(v.Timezone); !ok {
				return nil, errors.New("invalid persisted alarm timezone")
			}
		}
	}
	return s, nil
}
func (s *alarmStore) save(next []alarm) error {
	b, e := json.Marshal(next)
	if e != nil {
		return e
	}
	if len(b) > alarmFileLimit {
		return errors.New("alarm state too large")
	}
	dir := filepath.Dir(s.path)
	f, e := os.CreateTemp(dir, ".alarms-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, e = f.Write(b); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Rename(f.Name(), s.path); e != nil {
		return e
	}
	s.values = next // after rename the new state is visible, even if directory fsync fails
	d, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}

type alarmProblem struct {
	status        int
	code, message string
}

func alarmStorageProblem() *alarmProblem {
	return &alarmProblem{500, "storage_failed", "Cannot persist alarm state"}
}
func (p *alarmProblem) write(w http.ResponseWriter) { fail(w, p.status, p.code, p.message) }
func alarmLocation(name string) (*time.Location, bool) {
	if name == "" || name == "Local" || len(name) > 100 || strings.Contains(name, "..") {
		return nil, false
	}
	l, e := time.LoadLocation(name)
	return l, e == nil
}

// Resolve a local wall time to the earliest matching instant. Offset probes on
// either side distinguish the autumn overlap; nonexistent spring times are skipped.
func wallOccurrence(day, anchor time.Time, l *time.Location) (time.Time, bool) {
	y, m, d := day.Date()
	h, min, sec := anchor.Clock()
	ns := anchor.Nanosecond()
	nominal := time.Date(y, m, d, h, min, sec, ns, time.UTC)
	var earliest time.Time
	guess := time.Date(y, m, d, h, min, sec, ns, l)
	for _, probe := range []time.Time{guess, guess.Add(-36 * time.Hour), guess.Add(36 * time.Hour)} {
		_, off := probe.Zone()
		t := nominal.Add(-time.Duration(off) * time.Second)
		v := t.In(l)
		if v.Year() == y && v.Month() == m && v.Day() == d && v.Hour() == h && v.Minute() == min && v.Second() == sec && (earliest.IsZero() || t.Before(earliest)) {
			earliest = t
		}
	}
	return earliest, !earliest.IsZero()
}
func nextDaily(scheduled, now time.Time, l *time.Location) (time.Time, bool) {
	a := scheduled.In(l)
	n := now.In(l)
	// Calendar-day cursor in UTC (not local midnight, which can be skipped).
	day := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
	minDay := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
	if day.Before(minDay) {
		day = minDay
	}
	for i := 0; i < 8; i++ {
		if candidate, ok := wallOccurrence(day, a, l); ok && candidate.After(now) {
			return candidate.UTC(), true
		}
		day = day.AddDate(0, 0, 1)
	}
	return time.Time{}, false
}
func (s *alarmStore) list(kind string, due bool) []alarm {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := s.now()
	out := make([]alarm, 0, len(s.values))
	for _, v := range s.values {
		if kind != "" && v.Kind != kind {
			continue
		}
		if due && (v.Acknowledged || v.DueAt.After(now)) {
			continue
		}
		if due && v.Paused {
			continue
		}
		out = append(out, v)
	}
	return out
}
func (s *alarmStore) add(v alarm) (alarm, *alarmProblem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.values) >= alarmCountLimit {
		return alarm{}, &alarmProblem{409, "alarm_limit", "Delete completed alarms"}
	}
	var id [16]byte
	if _, e := rand.Read(id[:]); e != nil {
		return alarm{}, &alarmProblem{500, "random_failed", "Cannot create alarm"}
	}
	v.ID = hex.EncodeToString(id[:])
	v.DueAt = v.DueAt.UTC()
	next := append(append([]alarm{}, s.values...), v)
	if s.save(next) != nil {
		return alarm{}, alarmStorageProblem()
	}
	return v, nil
}
func (s *alarmStore) change(id, action string, expected *time.Time, seconds int) (alarm, *alarmProblem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, v := range s.values {
		if v.ID != id {
			continue
		}
		if action == "delete" {
			next := append(append([]alarm{}, s.values[:i]...), s.values[i+1:]...)
			if s.save(next) != nil {
				return alarm{}, alarmStorageProblem()
			}
			return v, nil
		}
		if expected != nil && !expected.Equal(v.DueAt) {
			if v.LastDue != nil && expected.Equal(*v.LastDue) && action == v.LastAction {
				return v, nil
			}
			return alarm{}, &alarmProblem{409, "stale_occurrence", "This occurrence is no longer current"}
		}
		if v.Acknowledged {
			if action == "ack" {
				return v, nil
			}
			return alarm{}, &alarmProblem{409, "already_acknowledged", "Alarm already acknowledged"}
		}
		now := s.now()
		if action == "pause" || action == "resume" {
			if v.Kind != "timer" {
				return alarm{}, &alarmProblem{409, "not_timer", "Pause is supported for timers only"}
			}
			if action == "pause" {
				if v.Paused {
					return alarm{}, &alarmProblem{409, "already_paused", "Timer already paused"}
				}
				remaining := int64(v.DueAt.Sub(now) / time.Second)
				if remaining < 1 {
					remaining = 1
				}
				v.Paused = true
				v.PausedRemainingSeconds = remaining
				v.LastAction = "pause"
			} else {
				if !v.Paused {
					return alarm{}, &alarmProblem{409, "not_paused", "Timer is not paused"}
				}
				rem := v.PausedRemainingSeconds
				if rem < 1 {
					rem = 1
				}
				v.DueAt = now.UTC().Add(time.Duration(rem) * time.Second)
				v.Paused = false
				v.PausedRemainingSeconds = 0
				v.LastAction = "resume"
			}
			next := append([]alarm{}, s.values...)
			next[i] = v
			if s.save(next) != nil {
				return alarm{}, alarmStorageProblem()
			}
			return v, nil
		}
		if v.DueAt.After(now) {
			if action != "snooze" || v.Kind != "timer" {
				return alarm{}, &alarmProblem{409, "not_due", "Alarm is not due yet"}
			}
		}
		oldDue := v.DueAt
		v.LastDue = &oldDue
		v.LastAction = action
		switch action {
		case "snooze":
			if v.Repeat != "" && v.ScheduledAt == nil {
				v.ScheduledAt = &oldDue
			}
			v.DueAt = now.UTC().Add(time.Duration(seconds) * time.Second)
		case "ack":
			if v.Repeat != "" {
				l, ok := alarmLocation(v.Timezone)
				if !ok {
					return alarm{}, alarmStorageProblem()
				}
				base := oldDue
				if v.ScheduledAt != nil {
					base = *v.ScheduledAt
				}
				t, ok := nextAlarmOccurrence(v.Repeat, base, now, l)
				if !ok {
					return alarm{}, alarmStorageProblem()
				}
				v.DueAt = t
				v.ScheduledAt = nil
			} else {
				v.Acknowledged = true
			}
		}
		next := append([]alarm{}, s.values...)
		next[i] = v
		if s.save(next) != nil {
			return alarm{}, alarmStorageProblem()
		}
		return v, nil
	}
	return alarm{}, &alarmProblem{404, "not_found", "Alarm not found"}
}
func (p *alarmProblem) Error() string { return p.message }
func (a *alarmStore) createTimer(label string, duration time.Duration) (alarm, error) {
	if label == "" {
		label = "Таймер"
	}
	if !textOK(label, 120) || duration < time.Second || duration > time.Duration(timerLimitSeconds)*time.Second || duration%time.Second != 0 {
		return alarm{}, &alarmProblem{400, "invalid_timer", "duration_seconds must be 1..31536000; label up to 120 characters"}
	}
	v, p := a.add(alarm{Label: label, Kind: "timer", DueAt: a.now().UTC().Add(duration)})
	if p != nil {
		return alarm{}, p
	}
	return v, nil
}
func (a *alarmStore) createAlarm(label string, due time.Time, repeat, timezone string) (alarm, error) {
	now := a.now()
	if !textOK(label, 120) || !due.After(now) || due.After(now.AddDate(1, 0, 0)) {
		return alarm{}, &alarmProblem{400, "invalid_alarm", "Label required; due_at must be within the next year"}
	}
	if !validAlarmRepeat(repeat) {
		return alarm{}, &alarmProblem{400, "invalid_repeat", "Use daily, weekdays, weekends or weekly:mon,wed,fri in ISO weekday order"}
	}
	if repeat != "" || timezone != "" {
		l, ok := alarmLocation(timezone)
		if !ok {
			return alarm{}, &alarmProblem{400, "invalid_timezone", "An explicit IANA timezone is required"}
		}
		if !validFirstOccurrence(due, l, repeat) {
			return alarm{}, &alarmProblem{400, "invalid_first_occurrence", "Initial due_at must land on an enabled local weekday"}
		}
	}
	v, p := a.add(alarm{Label: label, Kind: "alarm", DueAt: due, Repeat: repeat, Timezone: timezone})
	if p != nil {
		return alarm{}, p
	}
	return v, nil
}
func createdAlarm(w http.ResponseWriter, v alarm, e error) {
	if e != nil {
		var p *alarmProblem
		if errors.As(e, &p) {
			p.write(w)
		} else {
			alarmStorageProblem().write(w)
		}
		return
	}
	respond(w, 201, v)
}
func (s *core) registerAlarms(m *http.ServeMux) {
	a := s.alarms
	list := func(kind string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query().Get("due")
			if q != "" && q != "true" && q != "false" {
				fail(w, 400, "invalid_filter", "due must be true or false")
				return
			}
			respond(w, 200, a.list(kind, q == "true"))
		}
	}
	m.HandleFunc("GET /v1/alarms", s.protected(list("")))
	m.HandleFunc("GET /v1/timers", s.protected(list("timer")))
	m.HandleFunc("POST /v1/alarms", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Label    string    `json:"label"`
			DueAt    time.Time `json:"due_at"`
			Repeat   string    `json:"repeat,omitempty"`
			Timezone string    `json:"timezone,omitempty"`
		}
		if !decode(w, r, &q) {
			return
		}
		v, e := a.createAlarm(q.Label, q.DueAt, q.Repeat, q.Timezone)
		createdAlarm(w, v, e)
	}))
	m.HandleFunc("POST /v1/timers", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Label    string `json:"label,omitempty"`
			Duration int    `json:"duration_seconds"`
		}
		if !decode(w, r, &q) {
			return
		}
		if q.Duration < 1 || q.Duration > timerLimitSeconds {
			fail(w, 400, "invalid_timer", "duration_seconds must be 1..31536000")
			return
		}
		v, e := a.createTimer(q.Label, time.Second*time.Duration(q.Duration))
		createdAlarm(w, v, e)
	}))
	m.HandleFunc("POST /v1/alarms/{id}/ack", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var expected *time.Time
		if raw := r.URL.Query().Get("due_at"); raw != "" {
			d, e := time.Parse(time.RFC3339Nano, raw)
			if e != nil {
				fail(w, 400, "invalid_occurrence", "due_at must be RFC3339")
				return
			}
			expected = &d
		}
		v, p := a.change(r.PathValue("id"), "ack", expected, 0)
		if p != nil {
			p.write(w)
			return
		}
		respond(w, 200, v)
	}))
	m.HandleFunc("POST /v1/alarms/{id}/snooze", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Seconds int        `json:"seconds"`
			DueAt   *time.Time `json:"due_at,omitempty"`
		}
		if !decode(w, r, &q) {
			return
		}
		if q.Seconds < 1 || q.Seconds > 86400 {
			fail(w, 400, "invalid_snooze", "seconds must be 1..86400")
			return
		}
		v, p := a.change(r.PathValue("id"), "snooze", q.DueAt, q.Seconds)
		if p != nil {
			p.write(w)
			return
		}
		respond(w, 200, v)
	}))
	for _, action := range []string{"pause", "resume"} {
		action := action
		m.HandleFunc("POST /v1/alarms/{id}/"+action, s.protected(func(w http.ResponseWriter, r *http.Request) {
			v, p := a.change(r.PathValue("id"), action, nil, 0)
			if p != nil {
				p.write(w)
				return
			}
			respond(w, 200, v)
		}))
	}
	m.HandleFunc("DELETE /v1/alarms/{id}", s.protected(func(w http.ResponseWriter, r *http.Request) {
		_, p := a.change(r.PathValue("id"), "delete", nil, 0)
		if p != nil {
			p.write(w)
			return
		}
		w.WriteHeader(204)
	}))
}
