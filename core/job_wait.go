package main

import (
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// All state, including waiter registration and row replacement, shares q.mu.
type jobWaitState struct{ clients map[string]chan struct{} }

func (s *jobWaitState) notifyLocked(old, next []stationJob) {
	if len(s.clients) == 0 {
		return
	}
	// Jobs are immutable except for delivery metadata. Only newly queued jobs
	// and changes to their redelivery time can make previously empty polls ready.
	before := make(map[string]stationJob, len(old))
	for _, j := range old {
		before[j.ID] = j
	}
	for _, j := range next {
		c := s.clients[j.DeviceID]
		if c == nil || j.Status != "queued" {
			continue
		}
		prev, ok := before[j.ID]
		if !ok || prev.DeviceID != j.DeviceID || prev.Status != j.Status || !prev.RetryAfter.Equal(j.RetryAfter) || !prev.Expires.Equal(j.Expires) {
			select {
			case c <- struct{}{}:
			default:
			}
		}
	}
}

func (s *jobWaitState) serve(q *deviceJobQueue, w http.ResponseWriter, r *http.Request, id string) {
	w.Header().Set("X-YaGPT-Long-Poll", "1")
	params, err := url.ParseQuery(r.URL.RawQuery)
	if values, ok := params["wait_ms"]; !ok && err == nil {
		q.list(w, id, true)
		return
	} else if err != nil || len(values) != 1 || values[0] == "" || len(values[0]) > 5 {
		fail(w, 400, "invalid_wait", "wait_ms must be an integer from 0 to 10000")
		return
	}
	raw := params.Get("wait_ms")
	for _, c := range raw {
		if c < '0' || c > '9' {
			fail(w, 400, "invalid_wait", "wait_ms must be an integer from 0 to 10000")
			return
		}
	}
	ms, err := strconv.Atoi(raw)
	if err != nil || ms > 10000 {
		fail(w, 400, "invalid_wait", "wait_ms must be an integer from 0 to 10000")
		return
	}
	if ms == 0 {
		q.list(w, id, true)
		return
	}
	deadline := time.Now().Add(time.Duration(ms) * time.Millisecond)
	var signal chan struct{}
	defer func() {
		if signal != nil {
			q.mu.Lock()
			delete(s.clients, id)
			q.mu.Unlock()
		}
	}()
	for r.Context().Err() == nil {
		q.mu.Lock()
		if q.load() != nil {
			q.mu.Unlock()
			jobStorage(w)
			return
		}
		if signal == nil && s.clients[id] != nil {
			q.mu.Unlock()
			w.Header().Set("Retry-After", "1")
			fail(w, 429, "poll_in_progress", "A poll is already active")
			return
		}
		now := q.now()
		delay := time.Until(deadline)
		jobs := []stationJob{}
		for _, j := range q.rows {
			if j.DeviceID != id || j.Status != "queued" || !j.Expires.After(now) || q.incompatible(j) {
				continue
			}
			if j.RetryAfter.After(now) {
				if d := j.RetryAfter.Sub(now); j.RetryAfter.Before(j.Expires) && d < delay {
					delay = d
				}
				continue
			}
			jobs = append(jobs, j)
		}
		if len(jobs) > 0 || delay <= 0 {
			q.mu.Unlock()
			respond(w, 200, map[string]any{"jobs": jobs})
			return
		}
		if signal == nil {
			if s.clients == nil {
				s.clients = make(map[string]chan struct{})
			}
			signal = make(chan struct{}, 1)
			s.clients[id] = signal
		}
		q.mu.Unlock()
		t := time.NewTimer(delay)
		select {
		case <-r.Context().Done():
			t.Stop()
			return
		case <-signal:
			t.Stop()
		case <-t.C:
		}
	}
}
