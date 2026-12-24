package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// A server-owned stopwatch. State is written only on start/pause/reset,
// never by the display ticker; wall-clock anchor survives server restarts.
const stopwatchMaxMillis int64 = 3650 * 24 * 60 * 60 * 1000

type stopwatchState struct {
	Elapsed   int64      `json:"elapsed_ms"`
	StartedAt *time.Time `json:"started_at,omitempty"`
}
type stopwatchSnapshot struct {
	Elapsed int64 `json:"elapsed_ms"`
	Running bool  `json:"running"`
}
type stopwatchStore struct {
	mu   sync.Mutex
	path string
	now  func() time.Time
}

func newStopwatchStore(path string) *stopwatchStore {
	return &stopwatchStore{path: path, now: time.Now}
}
func (s *stopwatchStore) load() (stopwatchState, error) {
	var st stopwatchState
	b, e := readLocalState(s.path, 4096, 0600)
	if os.IsNotExist(e) {
		return st, nil
	}
	if e != nil {
		return st, e
	}
	if json.Unmarshal(b, &st) != nil || st.Elapsed < 0 || st.Elapsed > stopwatchMaxMillis || (st.StartedAt != nil && st.StartedAt.IsZero()) {
		return stopwatchState{}, errors.New("invalid stopwatch state")
	}
	return st, nil
}
func (st stopwatchState) snapshot(now time.Time) stopwatchSnapshot {
	elapsed := st.Elapsed
	if st.StartedAt != nil && now.After(*st.StartedAt) {
		extra := now.Sub(*st.StartedAt).Milliseconds()
		if extra > stopwatchMaxMillis-elapsed {
			elapsed = stopwatchMaxMillis
		} else {
			elapsed += extra
		}
	}
	return stopwatchSnapshot{Elapsed: elapsed, Running: st.StartedAt != nil}
}
func (s *stopwatchStore) save(st stopwatchState) error {
	dir := filepath.Dir(s.path)
	f, e := os.CreateTemp(dir, ".stopwatch-")
	if e != nil {
		return e
	}
	defer f.Close()
	defer os.Remove(f.Name())
	if e = json.NewEncoder(f).Encode(st); e != nil {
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
	return syncRegistryDirectory(dir)
}
func (s *core) registerStopwatch(m *http.ServeMux, store *stopwatchStore) {
	handle := func(w http.ResponseWriter, r *http.Request) {
		store.mu.Lock()
		defer store.mu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		st, e := store.load()
		if e != nil {
			fail(w, 503, "stopwatch_storage", "Хранилище секундомера недоступно")
			return
		}
		now := store.now().UTC()
		if r.Method == "POST" {
			var in struct {
				Action string `json:"action"`
			}
			if !decode(w, r, &in) {
				return
			}
			changed := false
			switch in.Action {
			case "start":
				if st.StartedAt == nil {
					st.StartedAt = &now
					changed = true
				}
			case "pause":
				if st.StartedAt != nil {
					st.Elapsed = st.snapshot(now).Elapsed
					st.StartedAt = nil
					changed = true
				}
			case "reset":
				st = stopwatchState{}
				changed = true
			default:
				fail(w, 400, "invalid_stopwatch_action", "Выбери start, pause или reset")
				return
			}
			if changed && store.save(st) != nil {
				fail(w, 503, "stopwatch_storage", "Не удалось сохранить секундомер")
				return
			}
		}
		respond(w, 200, st.snapshot(now))
	}
	m.HandleFunc("GET /v1/stopwatch", s.protected(handle))
	m.HandleFunc("POST /v1/stopwatch", s.protected(handle))
}
