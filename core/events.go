package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Event diagnostics are ephemeral, bounded and contain no free-text fields.
const eventCapacity = 256
const eventMaxListeners = 8

type diagnosticEvent struct {
	ID         uint64    `json:"id"`
	At         time.Time `json:"at"`
	Kind       string    `json:"type"`
	Status     string    `json:"status"`
	DurationMS int64     `json:"duration_ms"`
	Device     string    `json:"device,omitempty"`
	Provider   string    `json:"provider,omitempty"`
	Model      string    `json:"model,omitempty"`
}
type eventStore struct {
	mu        sync.Mutex
	seq       uint64
	ring      [eventCapacity]diagnosticEvent
	totals    map[string]uint64
	listeners map[chan struct{}]struct{}
}
type eventPage struct {
	Items  []diagnosticEvent `json:"events"`
	Oldest uint64            `json:"oldest_id"`
	Latest uint64            `json:"latest_id"`
	Gap    bool              `json:"gap"`
	Stats  map[string]uint64 `json:"counts"`
}

// Only pass trusted deployment identifiers. Omit unknown model names instead of
// serializing arbitrary provider responses or request parameters.
var eventLabelRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)

func safeEventLabel(v string) string {
	if !eventLabelRE.MatchString(v) || strings.HasPrefix(v, "sk-") || strings.HasPrefix(v, "ghp_") || strings.HasPrefix(v, "github_pat_") {
		return ""
	}
	return v
}
func (s *eventStore) record(kind, status string, elapsed time.Duration, device, provider, model string) bool {
	switch kind {
	case "turn", "job", "model", "asr", "tts", "wake", "playback":
	default:
		return false
	}
	switch status {
	case "ok", "error", "cancelled", "timeout", "busy", "started":
	default:
		return false
	}
	if elapsed < 0 {
		return false
	}
	if elapsed > 24*time.Hour {
		elapsed = 24 * time.Hour
	}
	e := diagnosticEvent{At: time.Now().UTC(), Kind: kind, Status: status, DurationMS: elapsed.Milliseconds(), Device: safeEventLabel(device), Provider: safeEventLabel(provider), Model: safeEventLabel(model)}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	e.ID = s.seq
	s.ring[(e.ID-1)%eventCapacity] = e
	if s.totals == nil {
		s.totals = make(map[string]uint64)
	}
	s.totals[kind+"."+status]++
	for c := range s.listeners {
		select {
		case c <- struct{}{}:
		default:
		}
	}
	return true
}
func (s *eventStore) page(since uint64, limit int) eventPage {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := eventPage{Items: []diagnosticEvent{}, Latest: s.seq, Stats: make(map[string]uint64, len(s.totals))}
	for k, v := range s.totals {
		p.Stats[k] = v
	}
	if s.seq == 0 {
		p.Gap = since > 0
		return p
	}
	p.Oldest = 1
	if s.seq >= eventCapacity {
		p.Oldest = s.seq - eventCapacity + 1
	}
	if limit < 1 || limit > eventCapacity {
		limit = eventCapacity
	}
	from := p.Oldest
	if since > s.seq {
		p.Gap = true
	} else if since == s.seq {
		return p
	} else if since >= p.Oldest-1 {
		from = since + 1
	} else {
		p.Gap = since != 0
	}
	for i := from; i <= s.seq && len(p.Items) < limit; i++ {
		p.Items = append(p.Items, s.ring[(i-1)%eventCapacity])
	}
	return p
}
func (s *eventStore) subscribe() (chan struct{}, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.listeners) >= eventMaxListeners {
		return nil, nil
	}
	if s.listeners == nil {
		s.listeners = make(map[chan struct{}]struct{})
	}
	c := make(chan struct{}, 1)
	s.listeners[c] = struct{}{}
	return c, func() { s.mu.Lock(); delete(s.listeners, c); s.mu.Unlock() }
}
func (s *core) registerEvents(mux *http.ServeMux, store *eventStore) {
	mux.HandleFunc("GET /v1/events", s.protected(store.serve))
}
func (s *eventStore) serve(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	since := uint64(0)
	limit := 50
	bad := func() { fail(w, 400, "invalid_query", "Use numeric since and limit (1–256)") }
	if err != nil {
		bad()
		return
	}
	for k, vs := range q {
		if len(vs) != 1 || (k != "since" && k != "limit") {
			bad()
			return
		}
		v, e := strconv.ParseUint(vs[0], 10, 64)
		if e != nil {
			bad()
			return
		}
		if k == "since" {
			since = v
		} else if v == 0 || v > eventCapacity {
			bad()
			return
		} else {
			limit = int(v)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("Accept")), "text/event-stream") {
		respond(w, 200, s.page(since, limit))
		return
	}
	if q.Get("since") == "" && r.Header.Get("Last-Event-ID") != "" {
		v, e := strconv.ParseUint(r.Header.Get("Last-Event-ID"), 10, 64)
		if e != nil {
			bad()
			return
		}
		since = v
	}
	if _, ok := w.(http.Flusher); !ok {
		fail(w, 500, "stream_unavailable", "Streaming unavailable")
		return
	}
	c, done := s.subscribe()
	if c == nil {
		fail(w, 429, "events_busy", "Too many event streams")
		return
	}
	defer done()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	write := func(frame string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(3 * time.Second))
		_, e := fmt.Fprint(w, frame)
		return e == nil && rc.Flush() == nil
	}
	if !write(": connected\n\n") {
		return
	}
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	stop := time.NewTimer(55 * time.Second)
	defer stop.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-stop.C:
			return
		default:
		}
		p := s.page(since, limit)
		if p.Gap {
			if !write(fmt.Sprintf("event: reset\nid: 0\ndata: {\"oldest_id\":%d,\"latest_id\":%d}\n\n", p.Oldest, p.Latest)) {
				return
			}
			since = 0
		}
		for _, e := range p.Items {
			b, _ := json.Marshal(e)
			if !write(fmt.Sprintf("id: %d\nevent: diagnostic\ndata: %s\n\n", e.ID, b)) {
				return
			}
			since = e.ID
		}
		if since < p.Latest {
			continue
		}
		select {
		case <-r.Context().Done():
			return
		case <-stop.C:
			return
		case <-c:
		case <-heartbeat.C:
			if !write(": keepalive\n\n") {
				return
			}
		}
	}
}

func eventResult(ctx context.Context, e error) string {
	if ctx.Err() == context.DeadlineExceeded {
		return "timeout"
	}
	if ctx.Err() != nil {
		return "cancelled"
	}
	if e != nil {
		return "error"
	}
	return "ok"
}
