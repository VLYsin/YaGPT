package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

type lightingProfile struct {
	Effect               string   `json:"effect"`
	Colors               []string `json:"colors"`
	Brightness           int      `json:"brightness"`
	ClockBrightness      int      `json:"clock_brightness"`
	When                 string   `json:"when"`
	NightEnabled         bool     `json:"night_enabled"`
	NightStart           string   `json:"night_start"`
	NightEnd             string   `json:"night_end"`
	NightClockBrightness int      `json:"night_clock_brightness"`
}
type lightingStore struct {
	path string
	mu   sync.Mutex
}

var lightingColor = regexp.MustCompile("^[0-9A-Fa-f]{6}$")

func defaultLighting() lightingProfile {
	return lightingProfile{Effect: "solid", Colors: []string{"2080FF", "2080FF", "2080FF", "2080FF", "2080FF", "2080FF"}, Brightness: 50, ClockBrightness: 35, When: "speaking", NightEnabled: true, NightStart: "22:00", NightEnd: "07:00", NightClockBrightness: 25}
}
func (p lightingProfile) valid() bool {
	if p.Brightness < 0 || p.Brightness > 100 || p.ClockBrightness < 0 || p.ClockBrightness > 100 || p.NightClockBrightness < 0 || p.NightClockBrightness > 100 || len(p.Colors) != 6 {
		return false
	}
	if !validClockTime(p.NightStart) || !validClockTime(p.NightEnd) {
		return false
	}
	for _, c := range p.Colors {
		if !lightingColor.MatchString(c) {
			return false
		}
	}
	switch p.Effect {
	case "solid", "off", "pulse", "rainbow", "chase":
	default:
		return false
	}
	switch p.When {
	case "speaking", "conversation", "manual":
	default:
		return false
	}
	return true
}
func validClockTime(s string) bool {
	if len(s) != 5 || s[2] != ':' {
		return false
	}
	for i, r := range s {
		if i == 2 {
			continue
		}
		if r < '0' || r > '9' {
			return false
		}
	}
	h := int(s[0]-'0')*10 + int(s[1]-'0')
	m := int(s[3]-'0')*10 + int(s[4]-'0')
	return h <= 23 && m <= 59
}
func (s *lightingStore) read() (lightingProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, e := readLocalState(s.path, 4096, 0600)
	if os.IsNotExist(e) {
		return defaultLighting(), nil
	}
	if e != nil {
		return lightingProfile{}, e
	}
	p := defaultLighting()
	if json.Unmarshal(b, &p) != nil || !p.valid() {
		return lightingProfile{}, os.ErrInvalid
	}
	return p, nil
}
func (s *lightingStore) save(p lightingProfile) error {
	if !p.valid() {
		return os.ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, e := json.Marshal(p)
	if e != nil {
		return e
	}
	dir := filepath.Dir(s.path)
	f, e := haWriteTemp(dir, ".lighting-", b)
	if e != nil {
		return e
	}
	defer os.Remove(f)
	if e = os.Rename(f, s.path); e != nil {
		return e
	}
	d, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}
func (s *core) lightingRuntime(p lightingProfile) string {
	if s.device == nil || !s.device.online() {
		return "offline"
	}
	t := s.device.telemetryStore.latest()
	if t == nil || time.Since(t.LastChecked) > 35*time.Second || t.LightingState == "" {
		return "unconfirmed"
	}
	b, _ := json.Marshal(p)
	d := sha256.Sum256(b)
	if t.LightingDigest != hex.EncodeToString(d[:]) {
		return "pending"
	}
	return t.LightingState
}
func (s *core) registerLighting(mux *http.ServeMux, store *lightingStore) {
	handle := s.protected(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var p lightingProfile
		switch r.Method {
		case "GET":
			v, e := store.read()
			if e != nil {
				fail(w, 503, "lighting_read", "Cannot read staged lighting profile")
				return
			}
			p = v
		case "PUT":
			if !decode(w, r, &p) {
				return
			}
			if !p.valid() {
				fail(w, 400, "invalid_lighting", "Use six RGB colors, valid effect, timing and brightness")
				return
			}
			if e := store.save(p); e != nil {
				fail(w, 503, "lighting_write", "Cannot save staged profile")
				return
			}
		}
		respond(w, 200, map[string]any{"profile": p, "staged_only": true, "applied": false, "station_switched": false, "runtime": s.lightingRuntime(p)})
	})
	mux.HandleFunc("GET /v1/lighting", handle)
	mux.HandleFunc("PUT /v1/lighting", handle)
}
