package main

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"time"
)

// scopedAdminJobs deliberately does not use queue.list(device=false), which is an
// unfiltered historical admin view. Filter before inspecting/returning the job id.
func (q *deviceJobQueue) scopedAdminJobs(w http.ResponseWriter, id, key string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.load() != nil {
		jobStorage(w)
		return
	}
	now := q.now()
	items := []stationJob{}
	for n := len(q.rows) - 1; n >= 0; n-- {
		j := q.rows[n]
		if j.DeviceID != id {
			continue
		}
		if key != "" {
			if j.ID == key {
				respond(w, 200, jobView(j, now))
				return
			}
			continue
		}
		items = append(items, jobView(j, now))
	}
	if key != "" {
		fail(w, 404, "job_not_found", "Job not found")
		return
	}
	respond(w, 200, map[string]any{"jobs": items})
}
func (d *deviceRegistry) registerTargetJobs(m *http.ServeMux) {
	type targetFunc func(http.ResponseWriter, *http.Request, *deviceJobQueue, string)
	target := func(fn targetFunc) http.HandlerFunc {
		return d.s.protected(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			id := r.PathValue("station")
			d.mu.RLock()
			defer d.mu.RUnlock()
			for _, row := range d.records {
				if row.ID != id || row.Revoked {
					continue
				}
				q := d.s.jobQueue
				if q == nil {
					jobStorage(w)
					return
				}
				fn(w, r, q, row.ID)
				return
			}
			fail(w, 404, "device_not_found", "Secondary device not available")
		})
	}
	m.HandleFunc("GET /v1/device-registry/{station}/jobs", target(func(w http.ResponseWriter, r *http.Request, q *deviceJobQueue, id string) {
		q.scopedAdminJobs(w, id, "")
	}))
	m.HandleFunc("GET /v1/device-registry/{station}/jobs/{job}", target(func(w http.ResponseWriter, r *http.Request, q *deviceJobQueue, id string) {
		q.scopedAdminJobs(w, id, r.PathValue("job"))
	}))
	m.HandleFunc("POST /v1/device-registry/{station}/jobs", target(func(w http.ResponseWriter, r *http.Request, q *deviceJobQueue, id string) {
		var p struct {
			Operation string `json:"operation"`
			Value     *int   `json:"value,omitempty"`
			TTL       *int   `json:"ttl_seconds,omitempty"`
		}
		if !decode(w, r, &p) {
			return
		}
		switch p.Operation {
		case "status", "volume_get", "volume_set", "volume_up", "volume_down", "playback_stop":
		default:
			fail(w, 400, "invalid_job", "Operation is not available on secondary stations")
			return
		}
		if !(jobRequest{Operation: p.Operation, Value: p.Value, TTL: p.TTL}).valid() {
			fail(w, 400, "invalid_job", "Invalid volume or lifetime")
			return
		}
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.load() != nil {
			jobStorage(w)
			return
		}
		now := q.now().UTC()
		pending, own := 0, 0
		inactive := -1
		for _, j := range q.rows {
			if jobView(j, now).Status == "queued" {
				pending++
				if j.DeviceID == id {
					own++
				}
			}
		}
		// Do not evict an in-flight job, an ACK still within its lifetime or
		// a recent completed WAV whose client may retry a natural EOF receipt.
		if len(q.rows) >= jobCap {
			inactive = secondaryEviction(q.rows, id, now)
		}
		// Reserve half the pending queue for the primary.
		secondPending := 0
		for _, j := range q.rows {
			if jobView(j, now).Status == "queued" && (d.s.device == nil || j.DeviceID != d.s.device.snapshot().ID) {
				secondPending++
			}
		}
		if pending >= pendingCap || secondPending >= pendingCap/2 || own >= 4 || len(q.rows) >= jobCap && inactive < 0 {
			fail(w, 429, "queue_full", "Wait for queued jobs to finish")
			return
		}
		var b [16]byte
		if _, e := rand.Read(b[:]); e != nil {
			jobStorage(w)
			return
		}
		ttl := 120
		if p.TTL != nil {
			ttl = *p.TTL
		}
		j := stationJob{ID: hex.EncodeToString(b[:]), DeviceID: id, Operation: p.Operation, Value: p.Value, Created: now, Expires: now.Add(time.Duration(ttl) * time.Second), Status: "queued"}
		rows := append([]stationJob(nil), q.rows...)
		if len(rows) >= jobCap {
			rows = append(rows[:inactive], rows[inactive+1:]...)
		}
		if q.save(append(rows, j)) != nil {
			jobStorage(w)
			return
		}
		if q.events != nil {
			q.events.record("job", "started", 0, id, "", "")
		}
		respond(w, 201, j)
	}))
}

func secondaryEviction(rows []stationJob, owner string, now time.Time) int {
	counts := make(map[string]int)
	for _, j := range rows {
		counts[j.DeviceID]++
	}
	best := -1
	for i, j := range rows {
		if j.Expires.After(now) {
			continue
		}
		if j.Operation == "media_play" && j.Status == "completed" && (j.PlaybackFinishedAt.IsZero() && now.Sub(j.Expires) < 2*time.Hour || !j.PlaybackFinishedAt.IsZero() && now.Sub(j.PlaybackFinishedAt) < time.Hour) {
			continue
		}
		if best < 0 {
			best = i
			continue
		}
		old := rows[best]
		if j.DeviceID == owner && old.DeviceID != owner || (j.DeviceID == owner) == (old.DeviceID == owner) && (counts[j.DeviceID] > counts[old.DeviceID] || counts[j.DeviceID] == counts[old.DeviceID] && j.Created.Before(old.Created)) {
			best = i
		}
	}
	return best
}
