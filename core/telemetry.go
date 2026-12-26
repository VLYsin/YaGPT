package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"sync/atomic"
	"time"
)

// A gateway corresponds to one authenticated device. No client-supplied ID,
// timestamp, free text, additional keys or history are retained.
type telemetryStore struct {
	sample atomic.Pointer[deviceTelemetry]
}
type deviceTelemetry struct {
	WakeListener   string `json:"wake_listener,omitempty"`
	WakeEvent      string `json:"wake_event,omitempty"`
	LightingState  string `json:"lighting_state,omitempty"`
	LightingDigest string `json:"lighting_digest,omitempty"`
	deviceExtraMetrics
	WakeMode      string    `json:"wake_last_mode,omitempty"`
	WakeResult    string    `json:"wake_last_result,omitempty"`
	WakeElapsed   *int64    `json:"wake_last_elapsed_ms,omitempty"`
	LastChecked   time.Time `json:"last_checked"`
	Version       string    `json:"client_version"`
	Uptime        *uint64   `json:"uptime_s,omitempty"`
	RSS           *uint64   `json:"rss_kib,omitempty"`
	Available     *uint64   `json:"mem_available_kib,omitempty"`
	Muted         *bool     `json:"mic_muted,omitempty"`
	Capture       *bool     `json:"capture_running,omitempty"`
	Busy          *bool     `json:"audio_busy,omitempty"`
	JobsReady     *bool     `json:"jobs_ready,omitempty"`
	DialogReady   *bool     `json:"dialog_ready,omitempty"`
	ExplicitReady *bool     `json:"explicit_listen_ready,omitempty"`
}

var telemetryVersion = regexp.MustCompile(`^[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}$`)

func (s *telemetryStore) latest() *deviceTelemetry { return s.sample.Load() }
func parseTelemetry(b []byte) (deviceTelemetry, error) {
	var t deviceTelemetry
	bad := errors.New("invalid telemetry")
	dec := json.NewDecoder(bytes.NewReader(b))
	first, e := dec.Token()
	if e != nil || first != json.Delim('{') {
		return t, bad
	}
	seen := map[string]bool{}
	for dec.More() {
		key, e := dec.Token()
		k, ok := key.(string)
		if e != nil || !ok || seen[k] {
			return t, bad
		}
		seen[k] = true
		var raw json.RawMessage
		if dec.Decode(&raw) != nil || bytes.Equal(raw, []byte("null")) {
			return t, bad
		}
		switch k {
		case "lighting_state":
			if json.Unmarshal(raw, &t.LightingState) != nil || (t.LightingState != "staged" && t.LightingState != "blocked" && t.LightingState != "standalone_applied") {
				return t, bad
			}
		case "lighting_digest":
			if json.Unmarshal(raw, &t.LightingDigest) != nil || !fixedLowerHex(t.LightingDigest) {
				return t, bad
			}
		case "client_version":
			if json.Unmarshal(raw, &t.Version) != nil || !telemetryVersion.MatchString(t.Version) {
				return t, bad
			}
		case "uptime_s", "rss_kib", "mem_available_kib":
			var n uint64
			if json.Unmarshal(raw, &n) != nil {
				return t, bad
			}
			switch k {
			case "uptime_s":
				if n > 3155760000 {
					return t, bad
				}
				t.Uptime = &n
			case "rss_kib":
				if n > 1<<34 {
					return t, bad
				}
				t.RSS = &n
			default:
				if n > 1<<34 {
					return t, bad
				}
				t.Available = &n
			}
		case "mic_muted", "capture_running", "audio_busy", "jobs_ready", "explicit_listen_ready", "dialog_ready":
			var v bool
			if json.Unmarshal(raw, &v) != nil {
				return t, bad
			}
			switch k {
			case "mic_muted":
				t.Muted = &v
			case "capture_running":
				t.Capture = &v
			case "jobs_ready":
				t.JobsReady = &v
			case "explicit_listen_ready":
				t.ExplicitReady = &v
			case "dialog_ready":
				t.DialogReady = &v
			default:
				t.Busy = &v
			}
		case "wake_listener":
			if json.Unmarshal(raw, &t.WakeListener) != nil {
				return t, bad
			}
			switch t.WakeListener {
			case "server", "local_go", "disabled", "native_owner", "mic_unavailable", "audio_busy", "model_error", "capture_error", "listening", "processing":
			default:
				return t, bad
			}
		case "wake_event":
			if json.Unmarshal(raw, &t.WakeEvent) != nil {
				return t, bad
			}
			switch t.WakeEvent {
			case "no_question", "filtered", "recognizer_failed", "command", "played", "turn_failed":
			default:
				return t, bad
			}
		case "wake_last_mode":
			if json.Unmarshal(raw, &t.WakeMode) != nil || (t.WakeMode != "listen" && t.WakeMode != "dialog") {
				return t, bad
			}
		case "wake_last_result":
			if json.Unmarshal(raw, &t.WakeResult) != nil {
				return t, bad
			}
			switch t.WakeResult {
			case "accepted", "display_unavailable", "muted", "busy", "no_speech", "packet_dropout", "cancelled", "dispatch_ok", "dispatch_error", "audio_unavailable":
			default:
				return t, bad
			}
		case "wake_last_elapsed_ms":
			var n int64
			if json.Unmarshal(raw, &n) != nil || n < 0 || n > 300000 {
				return t, bad
			}
			t.WakeElapsed = &n
		default:
			if !t.acceptExtra(k, raw) {
				return t, bad
			}
		}
	}
	if (t.LightingState == "") != (t.LightingDigest == "") {
		return t, bad
	}
	if (t.WakeMode != "" || t.WakeResult != "" || t.WakeElapsed != nil) && (t.WakeMode == "" || t.WakeResult == "" || t.WakeElapsed == nil) {
		return t, bad
	}
	if end, e := dec.Token(); e != nil || end != json.Delim('}') || dec.Decode(new(any)) != io.EOF || t.Version == "" {
		return t, bad
	}
	return t, nil
}
func (s *telemetryStore) accept(w http.ResponseWriter, r *http.Request) bool {
	mt, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || mt != "application/json" {
		fail(w, 415, "telemetry_type", "Expected JSON")
		return false
	}
	b, e := io.ReadAll(io.LimitReader(r.Body, 1025))
	if e != nil || len(b) > 1024 {
		fail(w, 413, "telemetry_size", "Telemetry payload exceeds limit")
		return false
	}
	t, e := parseTelemetry(b)
	if e != nil {
		fail(w, 400, "telemetry_invalid", "Invalid device metrics")
		return false
	}
	t.LastChecked = time.Now().UTC()
	s.sample.Store(&t)
	return true
}
