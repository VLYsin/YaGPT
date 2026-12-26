package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

const jobCap = 128
const pendingCap = 32

type jobRequest struct {
	Operation    string `json:"operation"`
	Value        *int   `json:"value,omitempty"`
	Text         string `json:"text,omitempty"`
	MediaID      string `json:"media_id,omitempty"`
	RadioID      string `json:"radio_id,omitempty"`
	SoundCloudID string `json:"soundcloud_id,omitempty"`
	YouTubeID    string `json:"youtube_id,omitempty"`
	VolumeTarget string `json:"volume_target,omitempty"`
	Tone         string `json:"tone,omitempty"`
	TTL          *int   `json:"ttl_seconds,omitempty"`
}
type stationJob struct {
	PlaybackFinishedAt time.Time `json:"playback_finished_at,omitzero"`
	ID                 string    `json:"id"`
	DeviceID           string    `json:"device_id"`
	Operation          string    `json:"operation"`
	Value              *int      `json:"value,omitempty"`
	Text               string    `json:"text,omitempty"`
	MediaID            string    `json:"media_id,omitempty"`
	RadioID            string    `json:"radio_id,omitempty"`
	SoundCloudID       string    `json:"soundcloud_id,omitempty"`
	YouTubeID          string    `json:"youtube_id,omitempty"`
	VolumeTarget       string    `json:"volume_target,omitempty"`
	Tone               string    `json:"tone,omitempty"`
	Created            time.Time `json:"created_at"`
	Expires            time.Time `json:"expires_at"`
	Status             string    `json:"status"`
	Message            string    `json:"message,omitempty"`
	RetryAfter         time.Time `json:"retry_after,omitzero"`
}
type jobAck struct {
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}
type deviceJobQueue struct {
	wait    jobWaitState
	events  *eventStore
	primary *deviceGateway
	mu      sync.Mutex
	path    string
	now     func() time.Time
	loaded  bool
	rows    []stationJob
}

func newDeviceJobQueue(path string) *deviceJobQueue {
	return &deviceJobQueue{path: path, now: time.Now}
}
func jobHex(s string) bool { return len(s) == 32 && strings.Trim(s, "0123456789abcdef") == "" }
func jobText(s string, max int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= max && strings.IndexFunc(s, unicode.IsControl) < 0
}
func (r jobRequest) valid() bool {
	if r.TTL != nil && (*r.TTL < 1 || *r.TTL > 3600) {
		return false
	}
	if r.Operation != "say" && r.Text != "" || r.Operation != "media_play" && r.MediaID != "" || r.Operation != "radio_play" && r.RadioID != "" || r.Operation != "soundcloud_play" && r.SoundCloudID != "" || r.Operation != "youtube_play" && r.YouTubeID != "" {
		return false
	}
	if r.Tone != "" && r.Operation != "alarm_tone_set" {
		return false
	}
	if r.VolumeTarget != "" && r.Operation != "volume_set" && r.Operation != "volume_up" && r.Operation != "volume_down" && r.Operation != "volume_get" {
		return false
	}
	if r.VolumeTarget != "" && r.VolumeTarget != "music" && r.VolumeTarget != "alarm" && r.VolumeTarget != "speech" && r.VolumeTarget != "timer" {
		return false
	}
	switch r.Operation {
	case "volume_set":
		return r.Value != nil && *r.Value >= 0 && *r.Value <= 100
	case "volume_up", "volume_down":
		return r.Value == nil || (*r.Value >= 5 && *r.Value <= 20)
	case "say":
		return (r.Value == nil || (*r.Value >= 0 && *r.Value <= 100)) && strings.TrimSpace(r.Text) != "" && jobText(r.Text, 300)
	case "media_play":
		return r.Value == nil && jobHex(r.MediaID)
	case "radio_play":
		return r.Value == nil && radioID.MatchString(r.RadioID)
	case "soundcloud_play":
		return r.Value == nil && soundCloudIDOK(r.SoundCloudID)
	case "youtube_play":
		return r.Value == nil && youtubeIDOK(r.YouTubeID)
	case "alarm_tone_set":
		return r.Value == nil && (r.Tone == "soft" || r.Tone == "gentle" || r.Tone == "classic" || r.Tone == "bright")
	case "listen", "listen_cancel", "dialog":
		return r.Value == nil && (r.TTL == nil || *r.TTL <= 10)
	case "status", "volume_get", "playback_stop", "playback_pause", "playback_resume":
		return r.Value == nil
	case "alarm_stop", "alarm_snooze", "alarm_resume":
		return r.Value == nil
	}
	return false
}

// All operations hold mu. A failed write never replaces the visible queue.
func (q *deviceJobQueue) load() error {
	if q.loaded {
		return nil
	}
	f, e := os.OpenFile(q.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(e, os.ErrNotExist) {
		q.loaded = true
		return nil
	}
	if e != nil {
		return e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return e
	}
	if !st.Mode().IsRegular() || st.Mode().Perm() != 0600 {
		return errors.New("invalid queue file")
	}
	raw, e := readLimited(f, 512*1024)
	if e != nil {
		return e
	}
	var rows []stationJob
	if e = json.Unmarshal(raw, &rows); e != nil {
		return e
	}
	if len(rows) > jobCap {
		return errors.New("invalid queue size")
	}
	seen := map[string]bool{}
	for _, j := range rows {
		args := jobRequest{
			Operation: j.Operation, Value: j.Value, Text: j.Text, MediaID: j.MediaID, RadioID: j.RadioID,
			SoundCloudID: j.SoundCloudID, YouTubeID: j.YouTubeID, VolumeTarget: j.VolumeTarget, Tone: j.Tone,
		}
		if !jobHex(j.ID) || seen[j.ID] || !deviceIDPattern.MatchString(j.DeviceID) || !args.valid() || !j.Expires.After(j.Created) || !jobText(j.Message, 160) || (!j.PlaybackFinishedAt.IsZero() && (j.Operation != "media_play" || j.Status != "completed")) || (j.Status != "queued" && j.Status != "completed" && j.Status != "failed") {
			return errors.New("invalid persisted job")
		}
		seen[j.ID] = true
	}
	q.rows = rows
	q.loaded = true
	return nil
}
func (q *deviceJobQueue) save(rows []stationJob) error {
	d := filepath.Dir(q.path)
	f, e := os.CreateTemp(d, ".station-jobs-")
	if e != nil {
		return e
	}
	defer f.Close()
	defer os.Remove(f.Name())
	if e = json.NewEncoder(f).Encode(rows); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Rename(f.Name(), q.path); e != nil {
		return e
	}
	q.wait.notifyLocked(q.rows, rows)
	q.rows = rows
	dir, e := os.Open(d)
	if e != nil {
		return e
	}
	defer dir.Close()
	return dir.Sync()
}
func jobView(j stationJob, now time.Time) stationJob {
	if j.Status == "queued" && !j.Expires.After(now) {
		j.Status = "expired"
	}
	return j
}
func jobStorage(w http.ResponseWriter) {
	fail(w, 503, "job_storage", "Device job storage is unavailable")
}

// Refuse a new recording on an explicit mute, even if a stale readiness
// flag says otherwise. Cancellation uses the job channel, not the microphone.
func (t *deviceTelemetry) readyForMicJob(op string) bool {
	if t == nil || time.Since(t.LastChecked) > 12*time.Second {
		return false
	}
	if op == "listen_cancel" {
		return t.JobsReady != nil && *t.JobsReady
	}
	if t.Muted != nil && *t.Muted {
		return false
	}
	switch op {
	case "listen":
		return t.ExplicitReady != nil && *t.ExplicitReady
	case "dialog":
		return t.DialogReady != nil && *t.DialogReady
	}
	return false
}

// The 0.8 client accepts a say job but silently plays it at its usual
// speech volume, even for value=0. Keep ordinary announcements compatible.
// Telemetry versions are validated as three numeric components on input.
func (t *deviceTelemetry) supportsSayVolume() bool {
	if t == nil {
		return false
	}
	major, rest, _ := strings.Cut(t.Version, ".")
	minor, _, _ := strings.Cut(rest, ".")
	ma, _ := strconv.Atoi(major)
	mi, _ := strconv.Atoi(minor)
	return ma > 0 || mi >= 9
}

func (d *deviceGateway) legacySayVolume() bool {
	if d == nil {
		return false
	}
	t := d.telemetryStore.latest()
	return t != nil && !t.supportsSayVolume()
}

func rejectLegacyVolume(w http.ResponseWriter) {
	fail(w, 409, "say_volume_unsupported", "Per-announcement volume requires station client 0.9.0 or newer")
}

// Recheck on delivery too, including a long poll woken after a downgrade.
func (q *deviceJobQueue) incompatible(j stationJob) bool {
	return j.Operation == "say" && j.Value != nil && q.primary.legacySayVolume()
}

func (s *core) registerJobs(m *http.ServeMux, q *deviceJobQueue) {
	q.mu.Lock()
	q.events = &s.events
	q.primary = s.device
	q.mu.Unlock()
	m.HandleFunc("POST /v1/device/jobs", s.protected(func(w http.ResponseWriter, r *http.Request) {
		if s.device == nil {
			fail(w, 409, "no_device", "No device is configured")
			return
		}
		var p jobRequest
		if !decode(w, r, &p) {
			return
		}
		if !p.valid() {
			fail(w, 400, "invalid_job", "Unsupported operation, argument, or lifetime")
			return
		}
		if p.Operation == "say" && p.Value != nil && s.device.legacySayVolume() {
			rejectLegacyVolume(w)
			return
		}
		if p.Operation == "listen" || p.Operation == "listen_cancel" || p.Operation == "dialog" {
			if !s.device.online() || !s.device.telemetryStore.latest().readyForMicJob(p.Operation) {
				fail(w, 409, "listen_unavailable", "Explicit microphone window is not ready")
				return
			}
		}
		id := s.device.snapshot().ID
		if !deviceIDPattern.MatchString(id) {
			fail(w, 409, "no_device", "No device is configured")
			return
		}
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.load() != nil {
			jobStorage(w)
			return
		}
		now := q.now().UTC()
		pending := 0
		inactive := -1
		for i, j := range q.rows {
			if jobView(j, now).Status == "queued" {
				if (p.Operation == "listen" || p.Operation == "dialog") && j.DeviceID == id && (j.Operation == "listen" || j.Operation == "dialog") {
					fail(w, 409, "listen_pending", "A listening request is already queued")
					return
				}
				pending++
			} else if inactive < 0 {
				inactive = i
			}
		}
		if pending >= pendingCap {
			fail(w, 429, "queue_full", "Wait for pending jobs to finish")
			return
		}
		var bytes [16]byte
		if _, e := rand.Read(bytes[:]); e != nil {
			jobStorage(w)
			return
		}
		ttl := 120
		if p.Operation == "listen" || p.Operation == "listen_cancel" || p.Operation == "dialog" {
			ttl = 10
		}
		if p.TTL != nil {
			ttl = *p.TTL
		}
		j := stationJob{ID: hex.EncodeToString(bytes[:]), DeviceID: id, Operation: p.Operation, Value: p.Value, Text: p.Text, MediaID: p.MediaID, RadioID: p.RadioID, SoundCloudID: p.SoundCloudID, YouTubeID: p.YouTubeID, VolumeTarget: p.VolumeTarget, Tone: p.Tone, Created: now, Expires: now.Add(time.Duration(ttl) * time.Second), Status: "queued"}
		rows := append([]stationJob(nil), q.rows...)
		if len(rows) >= jobCap {
			if inactive < 0 {
				fail(w, 429, "queue_full", "Wait for pending jobs to finish")
				return
			}
			rows = append(rows[:inactive], rows[inactive+1:]...)
		}
		if j.Operation == "dialog" && !s.sessions.grantDialog(j.ID, j.DeviceID, j.Expires) {
			fail(w, 409, "dialog_grant_unavailable", "Could not authorize a fresh explicit dialog")
			return
		}
		if e := q.save(append(rows, j)); e != nil {
			if j.Operation == "dialog" {
				s.sessions.mu.Lock()
				delete(s.sessions.grants, j.ID)
				s.sessions.mu.Unlock()
			}
			jobStorage(w)
			return
		}
		if q.events != nil {
			q.events.record("job", "started", 0, id, "", "")
		}
		respond(w, 201, j)
	}))
	m.HandleFunc("GET /v1/device/jobs", s.protected(func(w http.ResponseWriter, r *http.Request) {
		if s.device == nil {
			respond(w, 200, map[string]any{"jobs": []stationJob{}})
			return
		}
		q.scopedAdminJobs(w, s.device.snapshot().ID, "")
	}))
	m.HandleFunc("GET /v1/device/jobs/{id}", s.protected(func(w http.ResponseWriter, r *http.Request) {
		if s.device == nil {
			fail(w, 404, "job_not_found", "Job not found")
			return
		}
		q.scopedAdminJobs(w, s.device.snapshot().ID, r.PathValue("id"))
	}))

}
func (q *deviceJobQueue) list(w http.ResponseWriter, id string, device bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.load() != nil {
		jobStorage(w)
		return
	}
	now := q.now()
	items := []stationJob{}
	for i := range q.rows {
		idx := len(q.rows) - 1 - i
		if device {
			idx = i
		}
		j := jobView(q.rows[idx], now)
		if device && (j.DeviceID != id || j.Status != "queued" || j.RetryAfter.After(now) || q.incompatible(j)) {
			continue
		}
		items = append(items, j)
	}
	respond(w, 200, map[string]any{"jobs": items})
}

// Called ONLY after dedicated device authentication. The trusted id must be the
// provisioned ID, never a request parameter. Repeated polls intentionally redeliver.
func (q *deviceJobQueue) handleDeviceJobs(w http.ResponseWriter, r *http.Request, id string) bool {
	path := r.URL.Path
	if path == "/device/v1/jobs" && r.Method == "GET" {
		q.wait.serve(q, w, r, id)
		return true
	}
	const p = "/device/v1/jobs/"
	if r.Method != "POST" || !strings.HasPrefix(path, p) || !strings.HasSuffix(path, "/ack") {
		return false
	}
	key := strings.TrimSuffix(strings.TrimPrefix(path, p), "/ack")
	if !jobHex(key) {
		fail(w, 404, "job_not_found", "Job not found")
		return true
	}
	var a jobAck
	if !decode(w, r, &a) {
		return true
	}
	if (a.Status != "busy" && a.Status != "completed" && a.Status != "failed") || !jobText(a.Message, 160) {
		fail(w, 400, "invalid_ack", "Invalid acknowledgement")
		return true
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.load() != nil {
		jobStorage(w)
		return true
	}
	now := q.now().UTC()
	for i, j := range q.rows {
		if j.ID != key || j.DeviceID != id {
			continue
		}
		if j.Status != "queued" {
			if j.Status == a.Status {
				respond(w, 200, j)
			} else {
				fail(w, 409, "ack_conflict", "Job is already terminal")
			}
			return true
		}
		if !j.Expires.After(now) {
			fail(w, 410, "job_expired", "Job has expired")
			return true
		}
		if a.Status == "busy" {
			if j.RetryAfter.After(now) {
				respond(w, 200, j)
				return true
			}
			j.RetryAfter = now.Add(5 * time.Second)
		} else {
			j.Status = a.Status
			j.Message = a.Message
			j.RetryAfter = time.Time{}
		}
		rows := append([]stationJob(nil), q.rows...)
		rows[i] = j
		if q.save(rows) != nil {
			jobStorage(w)
			return true
		}
		if q.events != nil {
			status := "error"
			if a.Status == "completed" {
				status = "ok"
			} else if a.Status == "busy" {
				status = "busy"
			}
			q.events.record("job", status, now.Sub(j.Created), id, "", "")
		}
		respond(w, 200, j)
		return true
	}
	fail(w, 404, "job_not_found", "Job not found")
	return true
}
