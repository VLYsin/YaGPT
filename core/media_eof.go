package main

import (
	"net/http"
	"strings"
	"time"
)

// handlePlaybackEOF is called only after device authentication. Completion is an
// observation, never authority to schedule another job. This protocol lacks a
// device boot nonce and a playback generation shared with local stop/replace.
func (q *deviceJobQueue) handlePlaybackEOF(w http.ResponseWriter, r *http.Request, owner string) bool {
	const prefix = "/device/v1/jobs/"
	const suffix = "/playback"
	path := r.URL.Path
	if r.Method != "POST" || !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, suffix) {
		return false
	}
	id := strings.TrimSuffix(strings.TrimPrefix(path, prefix), suffix)
	if !jobHex(id) || !deviceIDPattern.MatchString(owner) {
		fail(w, 404, "job_not_found", "Job not found")
		return true
	}
	var in struct {
		Outcome    string    `json:"outcome"`
		MediaID    string    `json:"media_id"`
		FinishedAt time.Time `json:"finished_at"`
	}
	if !decode(w, r, &in) {
		return true
	}
	if in.Outcome != "eof" || !mediaIDOK(in.MediaID) || in.FinishedAt.IsZero() {
		fail(w, 400, "invalid_playback", "Expected natural media EOF")
		return true
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.load() != nil {
		jobStorage(w)
		return true
	}
	for i, j := range q.rows {
		if j.ID != id || j.DeviceID != owner {
			continue
		}
		if j.Operation != "media_play" || j.MediaID != in.MediaID {
			fail(w, 404, "job_not_found", "No matching media job")
			return true
		}
		if !j.PlaybackFinishedAt.IsZero() {
			if j.PlaybackFinishedAt.Equal(in.FinishedAt) {
				w.WriteHeader(204)
			} else {
				fail(w, 410, "event_settled", "Different EOF already recorded")
			}
			return true
		}
		now := q.now().UTC()
		if in.FinishedAt.Before(j.Created.Add(-10*time.Second)) || in.FinishedAt.Before(now.Add(-time.Hour)) || in.FinishedAt.After(now.Add(10*time.Second)) {
			fail(w, 410, "event_stale", "Playback receipt outside accepted time window")
			return true
		}
		if j.Status == "queued" && j.Expires.After(now) {
			fail(w, 409, "start_unconfirmed", "Waiting for playback start acknowledgement")
			return true
		}
		if j.Status != "completed" {
			fail(w, 410, "start_failed", "Playback job did not start")
			return true
		}
		rows := append([]stationJob(nil), q.rows...)
		rows[i].PlaybackFinishedAt = in.FinishedAt.UTC()
		if q.save(rows) != nil {
			jobStorage(w)
			return true
		}
		if q.events != nil {
			q.events.record("playback", "ok", 0, owner, "", "")
		}
		w.WriteHeader(204)
		return true
	}
	fail(w, 404, "job_not_found", "Job not found")
	return true
}
