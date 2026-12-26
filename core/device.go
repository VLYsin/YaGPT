package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var deviceIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
var deviceAckPattern = regexp.MustCompile(`^/device/v1/alarms/[0-9a-f]{32}/(ack|snooze|pause|resume)$`)

type deviceConfig struct {
	Spotify   *stationSpotifyProfile `json:"spotify_profile,omitempty"`
	ID        string                 `json:"id"`
	Token     string                 `json:"token"`
	Provider  string                 `json:"provider"`
	Model     string                 `json:"model,omitempty"`
	Timezone  string                 `json:"timezone"`
	AlarmTone string                 `json:"alarm_tone,omitempty"`
}
type deviceGateway struct {
	telemetryStore
	cfgMu                         sync.RWMutex
	configPath                    string
	turnCount, turnOK, turnLastMS atomic.Uint64
	cfg                           deviceConfig
	lastSeen                      atomic.Int64
}

func (d *deviceGateway) snapshot() deviceConfig {
	d.cfgMu.RLock()
	defer d.cfgMu.RUnlock()
	return d.cfg
}

func loadDevice(path string, s *core) (*deviceGateway, error) {
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 {
		return nil, errors.New("device config must be a private file")
	}
	b, e := readLimited(f, 8192)
	if e != nil {
		return nil, e
	}
	var c deviceConfig
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF || !deviceIDPattern.MatchString(c.ID) || strings.EqualFold(c.ID, "admin") || len(c.Token) != 64 || c.Token == s.token || !s.validProvider(c.Provider) || len(c.Model) > 128 || !validStationAlarmTone(c.AlarmTone) {
		return nil, errors.New("invalid device config")
	}
	if _, e = hex.DecodeString(c.Token); e != nil {
		return nil, errors.New("invalid device token")
	}
	if _, ok := alarmLocation(c.Timezone); !ok {
		return nil, errors.New("invalid device timezone")
	}
	if c.Provider == "mock" && c.Model != "" && c.Model != "mock" {
		return nil, errors.New("invalid mock model")
	}
	if p, ok := s.providers[c.Provider]; ok {
		if _, e = p.selectModel(c.Model); e != nil {
			return nil, e
		}
	}
	return &deviceGateway{cfg: c, configPath: path}, nil
}
func (d *deviceGateway) online() bool {
	return d != nil && d.lastSeen.Load() > 0 && time.Since(time.Unix(0, d.lastSeen.Load())) < 35*time.Second
}
func (d *deviceGateway) info(voice voiceEngine) map[string]any {
	if d == nil {
		return map[string]any{"configured": false, "online": false}
	}
	cfg := d.snapshot()
	n := d.lastSeen.Load()
	v := map[string]any{"configured": true, "online": d.online(), "id": cfg.ID, "provider": cfg.Provider, "timezone": cfg.Timezone}
	v["capabilities"] = deviceCapabilities(cfg, voice)
	if t := d.telemetryStore.latest(); t != nil {
		v["telemetry"] = t
		v["say_volume_supported"] = t.supportsSayVolume()
	}
	v["turns_started"] = d.turnCount.Load()
	v["turns_completed"] = d.turnOK.Load()
	v["last_turn_ms"] = d.turnLastMS.Load()
	if n != 0 {
		v["last_seen"] = time.Unix(0, n).UTC().Format(time.RFC3339Nano)
	}
	return v
}
func (d *deviceGateway) handler(s *core, admin http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		cfg := d.snapshot()
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+cfg.Token)) != 1 || r.Header.Get("X-Device-ID") != cfg.ID {
			fail(w, 401, "device_unauthorized", "Device credential required")
			return
		}
		// Never expose the admin listener, token, provider configuration or arbitrary routing.
		path := r.URL.Path
		if s.handleDialogSessions(w, r, cfg) {
			d.lastSeen.Store(time.Now().UnixNano())
			return
		}
		if s.jobQueue != nil && s.jobQueue.handlePlaybackEOF(w, r, cfg.ID) {
			d.lastSeen.Store(time.Now().UnixNano())
			return
		}
		if s.jobQueue != nil && s.jobQueue.handleDeviceJobs(w, r, cfg.ID) {
			d.lastSeen.Store(time.Now().UnixNano())
			return
		}
		if r.Method == "GET" && path == "/device/v1/spotify-profile" {
			respond(w, 200, stationSpotifyView(cfg))
			return
		}
		if r.Method == "GET" && path == "/device/v1/lighting-profile" {
			d.lastSeen.Store(time.Now().UnixNano())
			var staged map[string]any
			if turnLocal(r.Context(), s, admin, "GET", "/v1/lighting", nil, &staged) != 200 {
				fail(w, 503, "lighting_read", "Staged lighting profile unavailable")
				return
			}
			// Read-only, paired primary only; no LED jobs or hardware commands.
			respond(w, 200, staged)
			return
		}
		if r.Method == "GET" && path == "/device/v1/capabilities" {
			d.lastSeen.Store(time.Now().UnixNano())
			respond(w, 200, deviceCapabilities(cfg, s.voice))
			return
		}
		if r.Method == "POST" && path == "/device/v1/turn-stream" {
			d.lastSeen.Store(time.Now().UnixNano())
			d.turnStream(s, admin, cfg, w, r)
			return
		}
		if r.Method == "POST" && path == "/device/v1/turn" {
			d.lastSeen.Store(time.Now().UnixNano())
			d.turn(s, admin, cfg, w, r)
			return
		}
		if r.Method == "POST" && path == "/device/v1/wake-check" {
			d.lastSeen.Store(time.Now().UnixNano())
			d.wakeCheck(w, r)
			return
		}
		if r.Method == "POST" && path == "/device/v1/speech-check" {
			d.lastSeen.Store(time.Now().UnixNano())
			d.speechCheck(w, r)
			return
		}
		if (r.Method == "GET" || r.Method == "POST") && path == "/device/v1/heartbeat" {
			if r.Method == "POST" && !d.telemetryStore.accept(w, r) {
				return
			}
			d.lastSeen.Store(time.Now().UnixNano())
			respond(w, 200, map[string]any{"status": "ready", "id": cfg.ID, "version": version, "provider": cfg.Provider, "timezone": cfg.Timezone, "alarm_tone": normalizedStationAlarmTone(cfg.AlarmTone), "log_level": configuredStationLogLevel(), "wake_diagnostics": true, "server_time": time.Now().UTC().Format(time.RFC3339Nano)})
			return
		}
		var target string
		method := r.Method
		query := url.Values{}
		body := r.Body
		switch {
		case method == "GET" && strings.HasPrefix(path, "/device/v1/radio/") && radioID.MatchString(strings.TrimPrefix(path, "/device/v1/radio/")):
			target = strings.TrimPrefix(path, "/device")
		case method == "GET" && strings.HasPrefix(path, "/device/v1/soundcloud/") && soundCloudIDOK(strings.TrimPrefix(path, "/device/v1/soundcloud/")):
			target = "/v1/soundcloud/stream/" + strings.TrimPrefix(path, "/device/v1/soundcloud/")
		case method == "GET" && strings.HasPrefix(path, "/device/v1/youtube/") && youtubeIDOK(strings.TrimPrefix(path, "/device/v1/youtube/")):
			target = "/v1/youtube/stream/" + strings.TrimPrefix(path, "/device/v1/youtube/")
			if r.URL.Query().Get("refresh") == "1" {
				query.Set("refresh", "1")
			}
		case (method == "GET" || method == "HEAD") && strings.HasPrefix(path, "/device/v1/media/") && mediaIDOK(strings.TrimPrefix(path, "/device/v1/media/")):
			target = strings.TrimPrefix(path, "/device")
		case method == "POST" && path == "/device/v1/stt":
			target = "/v1/stt"
		case method == "POST" && path == "/device/v1/tts":
			target = "/v1/tts"
		case method == "POST" && path == "/device/v1/chat":
			var q struct {
				Text      string `json:"text"`
				SessionID string `json:"session_id,omitempty"`
			}
			if !decode(w, r, &q) {
				return
			}
			if q.SessionID != "" {
				if !mediaIDOK(q.SessionID) || !textOK(q.Text, 2000) {
					fail(w, 400, "invalid_session", "Invalid session or question")
					return
				}
				s.work(w, r, func(ctx context.Context) {
					m := cfg.Model
					if cfg.Provider == "mock" && m == "" {
						m = "mock"
					}
					if m == "" {
						fail(w, 400, "invalid_model", "Configured model required for sessions")
						return
					}
					a, e := s.answerSession(ctx, cfg.ID, q.SessionID, cfg.Provider, m, q.Text)
					if e != nil {
						if isSessionError(e) {
							sessionFailure(w, e)
						} else {
							fail(w, 502, "provider_failed", "Configured provider unavailable")
						}
						return
					}
					respond(w, 200, map[string]string{"provider": cfg.Provider, "text": a})
				})
				return
			}
			b, _ := json.Marshal(question{Provider: cfg.Provider, Model: cfg.Model, Text: q.Text})
			body = io.NopCloser(bytes.NewReader(b))
			r.ContentLength = int64(len(b))
			target = "/v1/chat"
		case method == "POST" && path == "/device/v1/voice":
			execute, ok := voiceWAVExecute(w, r)
			if !ok {
				return
			}
			if execute {
				query.Set("execute", "true")
			}
			target = "/v1/voice"
			query.Set("provider", cfg.Provider)
			query.Set("model", cfg.Model)
		case method == "POST" && path == "/device/v1/commands":
			var q struct {
				Text       string `json:"text"`
				Execute    bool   `json:"execute"`
				Occurrence *struct {
					ID    string `json:"id"`
					DueAt string `json:"due_at"`
				} `json:"occurrence,omitempty"`
			}
			if !decode(w, r, &q) {
				return
			}
			// A distinct report intent lets older clients display server speech unchanged.
			if day, ok := parseWeatherIntent(normalizeCommand(q.Text)); ok && q.Occurrence == nil && textOK(q.Text, 300) {
				d.lastSeen.Store(time.Now().UnixNano())
				text := deviceWeatherSpeech(r.Context(), s, admin, day)
				respond(w, 200, localCommand{Intent: "weather_report", Text: text})
				return
			}
			payload := map[string]any{"text": q.Text, "execute": q.Execute, "timezone": cfg.Timezone}
			if q.Occurrence != nil {
				payload["occurrence"] = q.Occurrence
			}
			b, _ := json.Marshal(payload)
			body = io.NopCloser(bytes.NewReader(b))
			r.ContentLength = int64(len(b))
			target = "/v1/commands"
		case method == "GET" && path == "/device/v1/weather":
			target = "/v1/weather"
		case method == "GET" && path == "/device/v1/alarms":
			target = "/v1/alarms"
		case method == "POST" && deviceAckPattern.MatchString(path):
			if strings.HasSuffix(path, "/ack") {
				due := r.URL.Query().Get("due_at")
				if _, e := time.Parse(time.RFC3339Nano, due); e != nil {
					fail(w, 400, "invalid_occurrence", "Exact due_at required")
					return
				}
				query.Set("due_at", due)
			}
			target = strings.TrimPrefix(path, "/device")
		default:
			fail(w, 404, "device_route_not_found", "Route is not available to a station")
			return
		}
		d.lastSeen.Store(time.Now().UnixNano())
		// Fresh request context and URL; do not trust forwarded headers or user query.
		clone := r.Clone(r.Context())
		clone.URL = &url.URL{Path: target, RawQuery: query.Encode()}
		clone.RequestURI = clone.URL.RequestURI()
		clone.Body = body
		clone.Header = make(http.Header)
		clone.Header.Set("Authorization", "Bearer "+s.token)
		if r.Header.Get("Content-Type") != "" {
			clone.Header.Set("Content-Type", r.Header.Get("Content-Type"))
		}
		if strings.HasPrefix(target, "/v1/media/") {
			for _, k := range []string{"Range", "If-Range", "If-None-Match", "If-Modified-Since"} {
				if v := r.Header.Get(k); v != "" {
					clone.Header.Set(k, v)
				}
			}
		}
		admin.ServeHTTP(w, clone)
	})
}
func (s *core) deviceListener(ctx context.Context, admin http.Handler) (*http.Server, net.Listener, error) {
	if s.device == nil {
		return nil, nil, nil
	}
	cert, e := tls.LoadX509KeyPair(filepath.Join(dataDir, "device-tls", "server.crt"), filepath.Join(dataDir, "device-tls", "server.key"))
	if e != nil {
		return nil, nil, errors.New("device TLS certificate unavailable")
	}
	l, e := net.Listen("tcp", envOr("YAGPT_DEVICE_ADDR", ":8443"))
	if e != nil {
		return nil, nil, e
	}
	h := s.device.handler(s, admin)
	if s.registry != nil {
		h = s.registry.handler(h)
	}
	srv := &http.Server{Handler: h, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 100 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192, BaseContext: func(net.Listener) context.Context { return ctx }}
	return srv, tls.NewListener(l, srv.TLSConfig), nil
}
