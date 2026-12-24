package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

const calendarLimit = 256

type calendarEvent struct {
	ID    string    `json:"id"`
	Title string    `json:"title"`
	Start time.Time `json:"start_at"`
	End   time.Time `json:"end_at"`
	Zone  string    `json:"timezone"`
}
type calendarStore struct {
	mu   sync.Mutex
	path string
}

var calendarID = regexp.MustCompile("^[0-9a-f]{32}$")
var calBad = errors.New("invalid calendar event")
var calFull = errors.New("calendar full")
var calMissing = errors.New("calendar event not found")

func validCalFields(x calendarEvent) bool {
	_, ok := alarmLocation(x.Zone)
	return ok && x.Zone != "" && len(x.Zone) <= 100 && noteText(x.Title) && strings.TrimSpace(x.Title) == x.Title && x.End.After(x.Start) && x.End.Sub(x.Start) <= 31*24*time.Hour
}
func validCal(x calendarEvent) bool {
	return validCalFields(x) && x.Start.UTC().Year() >= 1970 && x.End.UTC().Year() <= 2199
}

// Preserve any valid old boundary record accepted using its supplied offset.
// New writes remain strict UTC; no legacy item is silently discarded.
func validCalStored(x calendarEvent) bool {
	if validCal(x) {
		return true
	}
	return validCalFields(x) && !x.Start.Before(time.Date(1969, 12, 31, 0, 0, 0, 0, time.UTC)) && x.End.Before(time.Date(2200, 1, 2, 0, 0, 0, 0, time.UTC))
}

func (s *calendarStore) load() ([]calendarEvent, error) {
	f, e := os.OpenFile(s.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(e, os.ErrNotExist) {
		return []calendarEvent{}, nil
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 512<<10 {
		return nil, errors.New("bad calendar store")
	}
	var a []calendarEvent
	d := json.NewDecoder(io.LimitReader(f, (512<<10)+1))
	d.DisallowUnknownFields()
	if d.Decode(&a) != nil || d.Decode(new(any)) != io.EOF || a == nil || len(a) > calendarLimit {
		return nil, errors.New("bad calendar store")
	}
	ids := make(map[string]bool, len(a))
	for _, x := range a {
		if !calendarID.MatchString(x.ID) || ids[x.ID] || !validCalStored(x) {
			return nil, errors.New("bad calendar store")
		}
		ids[x.ID] = true
	}
	return a, nil
}
func (s *calendarStore) save(a []calendarEvent) error {
	dir := filepath.Dir(s.path)
	f, e := os.CreateTemp(dir, ".calendar-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if e = json.NewEncoder(f).Encode(a); e != nil {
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
	d, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}
func (s *calendarStore) add(x calendarEvent) (calendarEvent, error) {
	if !validCal(x) {
		return calendarEvent{}, calBad
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, e := s.load()
	if e != nil {
		return calendarEvent{}, e
	}
	if len(a) >= calendarLimit {
		return calendarEvent{}, calFull
	}
	var b [16]byte
	if _, e = rand.Read(b[:]); e != nil {
		return calendarEvent{}, e
	}
	x.ID = hex.EncodeToString(b[:])
	for _, v := range a {
		if v.ID == x.ID {
			return calendarEvent{}, errors.New("id collision")
		}
	}
	x.Start = x.Start.UTC()
	x.End = x.End.UTC()
	return x, s.save(append(a, x))
}
func (s *calendarStore) del(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, e := s.load()
	if e != nil {
		return e
	}
	for i, x := range a {
		if x.ID == id {
			return s.save(append(a[:i], a[i+1:]...))
		}
	}
	return calMissing
}
func (s *calendarStore) between(start, end time.Time) ([]calendarEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, e := s.load()
	if e != nil {
		return nil, e
	}
	out := make([]calendarEvent, 0)
	for _, v := range a {
		if v.Start.Before(end) && v.End.After(start) {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Start.Equal(out[j].Start) {
			return out[i].ID < out[j].ID
		}
		return out[i].Start.Before(out[j].Start)
	})
	return out, nil
}
func calError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, calBad):
		fail(w, 400, "invalid_event", "Invalid title, time range or timezone")
	case errors.Is(e, calMissing):
		fail(w, 404, "event_not_found", "Event not found")
	case errors.Is(e, calFull):
		fail(w, 409, "calendar_full", "Calendar capacity reached")
	default:
		fail(w, 503, "calendar_storage", "Calendar unavailable")
	}
}
func (s *core) registerCalendar(m *http.ServeMux, store *calendarStore) {
	if store == nil {
		return
	}
	m.HandleFunc("GET /v1/calendar/events", s.protected(func(w http.ResponseWriter, r *http.Request) {
		q, parseErr := url.ParseQuery(r.URL.RawQuery)
		if parseErr != nil {
			calError(w, calBad)
			return
		}
		for k, vs := range q {
			if (k != "from" && k != "to" && k != "timezone") || len(vs) != 1 {
				calError(w, calBad)
				return
			}
		}
		zone := q.Get("timezone")
		if zone == "" {
			zone = "UTC"
		}
		loc, ok := alarmLocation(zone)
		if !ok {
			calError(w, calBad)
			return
		}
		from, to := q.Get("from"), q.Get("to")
		if from == "" && to == "" {
			from = time.Now().In(loc).Format("2006-01-02")
		}
		a, e := time.ParseInLocation("2006-01-02", from, loc)
		if e != nil || a.Format("2006-01-02") != from {
			calError(w, calBad)
			return
		}
		b := a.AddDate(0, 0, 1)
		if to != "" {
			b, e = time.ParseInLocation("2006-01-02", to, loc)
			if e != nil || b.Format("2006-01-02") != to {
				calError(w, calBad)
				return
			}
		}
		if !b.After(a) || b.After(a.AddDate(0, 0, 366)) {
			calError(w, calBad)
			return
		}
		rows, e := store.between(a, b)
		if e != nil {
			calError(w, e)
			return
		}
		respond(w, 200, map[string]any{"items": rows})
	}))
	m.HandleFunc("POST /v1/calendar/events", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Title string    `json:"title"`
			Start time.Time `json:"start_at"`
			End   time.Time `json:"end_at"`
			Zone  string    `json:"timezone"`
		}
		if !decode(w, r, &q) {
			return
		}
		x, e := store.add(calendarEvent{Title: q.Title, Start: q.Start, End: q.End, Zone: q.Zone})
		if e != nil {
			calError(w, e)
			return
		}
		respond(w, 201, x)
	}))
	m.HandleFunc("DELETE /v1/calendar/events/{id}", s.protected(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !calendarID.MatchString(id) {
			calError(w, calMissing)
			return
		}
		if e := store.del(id); e != nil {
			calError(w, e)
			return
		}
		w.WriteHeader(204)
	}))
}

var calVoiceAdd = regexp.MustCompile("(?i)^добавь в календарь (сегодня|завтра) в ([0-9]{1,2}:[0-9]{2}) (.+)$")

func (s *calendarStore) voice(text string, now time.Time, loc *time.Location, execute bool) (localCommand, bool) {
	if loc == nil {
		loc = time.UTC
	}
	text = strings.Join(strings.Fields(text), " ")
	cmd := strings.ToLower(strings.TrimSpace(strings.TrimRight(text, ".!?")))
	out := localCommand{Intent: "calendar"}
	today := now.In(loc)
	d := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, loc)
	if cmd == "что у меня сегодня в календаре" {
		cmd = "календарь на сегодня"
	} else if cmd == "что у меня завтра в календаре" {
		cmd = "календарь на завтра"
	}
	if cmd == "календарь на сегодня" || cmd == "календарь на завтра" || cmd == "покажи календарь на сегодня" || cmd == "покажи календарь на завтра" {
		if strings.HasSuffix(cmd, "завтра") {
			d = d.AddDate(0, 0, 1)
		}
		a, e := s.between(d, d.AddDate(0, 0, 1))
		if e != nil {
			out.Text = "Календарь сейчас недоступен."
			return out, true
		}
		if len(a) == 0 {
			out.Text = "Событий нет."
			return out, true
		}
		parts := []string{fmt.Sprintf("Событий: %d.", len(a))}
		for i, x := range a {
			if i == 3 {
				break
			}
			title := truncateRunes(x.Title, 90)
			parts = append(parts, x.Start.In(loc).Format("02.01 15:04")+" "+title+".")
		}
		out.Text = strings.Join(parts, " ")
		return out, true
	}
	m := calVoiceAdd.FindStringSubmatch(text)
	if m == nil {
		return localCommand{}, false
	}
	if strings.EqualFold(m[1], "завтра") {
		d = d.AddDate(0, 0, 1)
	}
	hm, e := time.Parse("15:04", m[2])
	if e != nil {
		out.Text = "Укажите часы и минуты."
		return out, true
	}
	y, mo, day := d.Date()
	t := time.Date(y, mo, day, hm.Hour(), hm.Minute(), 0, 0, loc)
	// A skipped or repeated wall clock is not safe to guess. Candidate offsets
	// before and after the date also cover half-hour DST transitions.
	wall := func(v time.Time) bool {
		a, b, c := v.In(loc).Date()
		return a == y && b == mo && c == day && v.In(loc).Hour() == hm.Hour() && v.In(loc).Minute() == hm.Minute()
	}
	_, off := t.Zone()
	amb := false
	for _, delta := range []time.Duration{-36 * time.Hour, 36 * time.Hour} {
		_, other := t.Add(delta).Zone()
		if other != off && wall(t.Add(time.Duration(off-other)*time.Second)) {
			amb = true
		}
	}
	x := calendarEvent{Title: m[3], Start: t, End: t.Add(time.Hour), Zone: loc.String()}
	if !validCal(x) || !wall(t) || amb || !t.After(now) {
		out.Text = "Время уже прошло, не существует или неоднозначно. Укажите точное время в календаре."
		return out, true
	}
	out.Text = "Событие на " + t.Format("02.01 15:04") + ", на один час: " + x.Title + "."
	if execute {
		if _, e = s.add(x); e != nil {
			out.Text = "Не удалось сохранить событие."
			return out, true
		}
		out.Executed = true
		out.Text = "Добавлено. " + out.Text
	}
	return out, true
}
