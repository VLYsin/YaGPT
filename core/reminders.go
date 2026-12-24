package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const reminderCap = 128
const reminderGrace = 5 * time.Minute

var errReminderFull = errors.New("reminder capacity")

type reminderInput struct {
	Text     string    `json:"text"`
	Due      time.Time `json:"due_at"`
	Repeat   string    `json:"repeat,omitempty"`
	Timezone string    `json:"timezone,omitempty"`
}
type reminder struct {
	reminderInput
	ID        string     `json:"id"`
	Device    string     `json:"device_id"`
	State     string     `json:"state"`
	LastDue   *time.Time `json:"last_due_at,omitempty"`
	LastJob   string     `json:"last_job_id,omitempty"`
	LastEvent string     `json:"last_event,omitempty"`
}
type reminderStore struct {
	mu     sync.Mutex
	path   string
	now    func() time.Time
	loaded bool
	rows   []reminder
}

func newReminderStore(path string) *reminderStore { return &reminderStore{path: path, now: time.Now} }
func (p reminderInput) valid() bool {
	_, ok := alarmLocation(p.Timezone)
	return ok && !p.Due.IsZero() && (p.Repeat == "once" || p.Repeat == "daily") && (jobRequest{Operation: "say", Text: p.Text}).valid()
}
func (s *reminderStore) load() error {
	if s.loaded {
		return nil
	}
	f, e := os.OpenFile(s.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(e, os.ErrNotExist) {
		s.loaded = true
		return nil
	}
	if e != nil {
		return e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil {
		return e
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return errors.New("invalid reminder file")
	}
	b, e := readLimited(f, 1024*1024)
	if e != nil {
		return e
	}
	var rows []reminder
	if e = json.Unmarshal(b, &rows); e != nil {
		return e
	}
	if rows == nil || len(rows) > reminderCap {
		return errors.New("invalid reminder data")
	}
	ids := map[string]bool{}
	for _, v := range rows {
		if !v.valid() || !jobHex(v.ID) || ids[v.ID] || !deviceIDPattern.MatchString(v.Device) || (v.State != "scheduled" && v.State != "finished") {
			return errors.New("invalid reminder record")
		}
		ids[v.ID] = true
	}
	s.rows = rows
	s.loaded = true
	return nil
}
func (s *reminderStore) save(rows []reminder) error {
	dir := filepath.Dir(s.path)
	f, e := os.CreateTemp(dir, ".reminders-")
	if e != nil {
		return e
	}
	defer f.Close()
	defer os.Remove(f.Name())
	if rows == nil {
		rows = []reminder{}
	}
	if e = json.NewEncoder(f).Encode(rows); e != nil {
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
	s.rows = rows
	d, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}

type reminderQueue interface {
	enqueueReminder(string, string, string, time.Time) error
}

func (q *deviceJobQueue) enqueueReminder(id, device, body string, expires time.Time) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if e := q.load(); e != nil {
		return e
	}
	now := q.now().UTC()
	pending, old := 0, -1
	for i, j := range q.rows {
		if j.ID == id {
			return nil
		}
		if jobView(j, now).Status == "queued" {
			pending++
		} else if old < 0 {
			old = i
		}
	}
	if !expires.After(now) {
		return errors.New("reminder expired")
	}
	if pending >= pendingCap {
		return errReminderFull
	}
	rows := append([]stationJob(nil), q.rows...)
	if len(rows) >= jobCap {
		if old < 0 {
			return errReminderFull
		}
		rows = append(rows[:old], rows[old+1:]...)
	}
	return q.save(append(rows, stationJob{ID: id, DeviceID: device, Operation: "say", Text: body, Created: now, Expires: expires, Status: "queued"}))
}
func reminderJobID(v reminder) string {
	h := sha256.Sum256([]byte("reminder:" + v.ID + ":" + v.Due.UTC().Format(time.RFC3339Nano)))
	return hex.EncodeToString(h[:16])
}

// tick serializes cancellation and delivery. A deterministic job ID makes an interrupted
// checkpoint retry idempotent while the corresponding bounded queue record exists.
func (s *reminderStore) tick(q reminderQueue) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.load(); e != nil {
		return e
	}
	now := s.now().UTC()
	for i, v := range s.rows {
		if v.State != "scheduled" || v.Due.After(now) {
			continue
		}
		due := v.Due
		v.LastDue = &due
		v.LastJob = ""
		v.LastEvent = "missed"
		if now.Before(due.Add(reminderGrace)) {
			id := reminderJobID(v)
			if e := q.enqueueReminder(id, v.Device, v.Text, due.Add(reminderGrace)); e != nil {
				return e
			}
			v.LastJob = id
			v.LastEvent = "queued"
		}
		v.State = "finished"
		if v.Repeat == "daily" {
			loc, ok := alarmLocation(v.Timezone)
			if !ok {
				return errors.New("timezone unavailable")
			}
			if next, ok := nextDaily(due, now, loc); ok {
				v.Due = next
				v.State = "scheduled"
			}
		}
		rows := append([]reminder(nil), s.rows...)
		rows[i] = v
		if e := s.save(rows); e != nil {
			return e
		}
	}
	return nil
}
func (s *reminderStore) run(ctx context.Context, q reminderQueue) {
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		_ = s.tick(q)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}
func (s *core) registerReminders(m *http.ServeMux, store *reminderStore) {
	unavailable := func(w http.ResponseWriter) { fail(w, 503, "reminder_storage", "Reminder storage unavailable") }
	m.HandleFunc("GET /v1/reminders", s.protected(func(w http.ResponseWriter, r *http.Request) {
		store.mu.Lock()
		defer store.mu.Unlock()
		if store.load() != nil {
			unavailable(w)
			return
		}
		rows := append([]reminder{}, store.rows...)
		respond(w, 200, map[string]any{"items": rows})
	}))
	m.HandleFunc("POST /v1/reminders", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var p reminderInput
		if !decode(w, r, &p) {
			return
		}
		p.Text = strings.TrimSpace(p.Text)
		if p.Repeat == "" {
			p.Repeat = "once"
		}
		if p.Timezone == "" {
			p.Timezone = "UTC"
		}
		now := store.now()
		if !p.valid() || !p.Due.After(now) || p.Due.After(now.AddDate(5, 0, 0)) {
			fail(w, 400, "invalid_reminder", "Provide text, a future RFC3339 due_at within five years, once/daily repeat and a valid timezone")
			return
		}
		if s.device == nil {
			fail(w, 409, "no_device", "No device configured")
			return
		}
		id := s.device.snapshot().ID
		if !deviceIDPattern.MatchString(id) {
			fail(w, 409, "no_device", "No device configured")
			return
		}
		store.mu.Lock()
		defer store.mu.Unlock()
		if store.load() != nil {
			unavailable(w)
			return
		}
		var b [16]byte
		if _, e := rand.Read(b[:]); e != nil {
			unavailable(w)
			return
		}
		v := reminder{reminderInput: p, ID: hex.EncodeToString(b[:]), Device: id, State: "scheduled"}
		rows := append([]reminder(nil), store.rows...)
		if len(rows) >= reminderCap {
			idx := -1
			for i, k := range rows {
				if k.State == "finished" {
					idx = i
					break
				}
			}
			if idx < 0 {
				fail(w, 429, "reminder_limit", "Cancel a scheduled reminder first")
				return
			}
			rows = append(rows[:idx], rows[idx+1:]...)
		}
		if store.save(append(rows, v)) != nil {
			unavailable(w)
			return
		}
		respond(w, 201, v)
	}))
	m.HandleFunc("DELETE /v1/reminders/{id}", s.protected(func(w http.ResponseWriter, r *http.Request) {
		store.mu.Lock()
		defer store.mu.Unlock()
		if store.load() != nil {
			unavailable(w)
			return
		}
		for i, v := range store.rows {
			if v.ID == r.PathValue("id") {
				rows := append([]reminder(nil), store.rows...)
				if store.save(append(rows[:i], rows[i+1:]...)) != nil {
					unavailable(w)
					return
				}
				w.WriteHeader(204)
				return
			}
		}
		fail(w, 404, "reminder_not_found", "Reminder not found")
	}))
}
