package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
)

type deviceSettings struct {
	Configured bool   `json:"configured"`
	ID         string `json:"id,omitempty"`
	Provider   string `json:"provider,omitempty"`
	Model      string `json:"model,omitempty"`
	Timezone   string `json:"timezone,omitempty"`
	AlarmTone  string `json:"alarm_tone,omitempty"`
}
type deviceSettingsRequest struct {
	Provider  string  `json:"provider"`
	Model     string  `json:"model,omitempty"`
	Timezone  string  `json:"timezone"`
	AlarmTone *string `json:"alarm_tone,omitempty"`
}

func deviceSettingsFrom(c deviceConfig) deviceSettings {
	return deviceSettings{true, c.ID, c.Provider, c.Model, c.Timezone, normalizedStationAlarmTone(c.AlarmTone)}
}
func validStationAlarmTone(v string) bool {
	switch v {
	case "", "default", "soft", "gentle", "classic", "bright":
		return true
	}
	return false
}
// persistAlarmTone updates the authoritative device setting so the next
// heartbeat does not overwrite the station's newly selected tone.
func (s *core) persistAlarmTone(tone string) error {
	if s.device == nil {
		return errors.New("device not configured")
	}
	if tone != "soft" && tone != "gentle" && tone != "classic" && tone != "bright" {
		return errors.New("invalid alarm tone")
	}
	d := s.device
	d.cfgMu.Lock()
	defer d.cfgMu.Unlock()
	next := d.cfg
	next.AlarmTone = tone
	if e := atomicDeviceConfig(d.configPath, next); e != nil {
		return e
	}
	d.cfg = next
	return nil
}
func normalizedStationAlarmTone(v string) string {
	if v == "" {
		return "default"
	}
	return v
}
func (s *core) validateSettings(q deviceSettingsRequest) error {
	if q.AlarmTone != nil && !validStationAlarmTone(*q.AlarmTone) {
		return errors.New("invalid alarm tone")
	}
	if !s.validProvider(q.Provider) || len(q.Model) > 128 {
		return errors.New("unknown provider or invalid model")
	}
	if _, ok := alarmLocation(q.Timezone); !ok {
		return errors.New("invalid IANA timezone")
	}
	if q.Provider == "mock" && q.Model != "" && q.Model != "mock" {
		return errors.New("invalid mock model")
	}
	if p, ok := s.providers[q.Provider]; ok {
		if _, e := p.selectModel(q.Model); e != nil {
			return errors.New("model not available for provider")
		}
	}
	if q.Provider == "chatgpt" && !connected() {
		return errors.New("ChatGPT profile is not connected")
	}
	return nil
}
func atomicDeviceConfig(path string, cfg deviceConfig) error {
	if path == "" {
		return errors.New("missing settings path")
	}
	b, e := json.Marshal(cfg)
	if e != nil {
		return e
	}
	dir := filepath.Dir(path)
	f, e := os.CreateTemp(dir, ".device-config-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if e = f.Chmod(0600); e != nil {
		return e
	}
	if _, e = f.Write(b); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Rename(f.Name(), path); e != nil {
		return e
	}
	// Rename makes the file visible even if directory fsync fails; the calling
	// gateway updates its in-memory copy to match visible state after rename.
	d, e := os.Open(dir)
	if e == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
func (s *core) registerDeviceSettings(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/device/settings", s.protected(func(w http.ResponseWriter, r *http.Request) {
		if s.device == nil {
			respond(w, 200, deviceSettings{})
			return
		}
		respond(w, 200, deviceSettingsFrom(s.device.snapshot()))
	}))
	mux.HandleFunc("PUT /v1/device/settings", s.protected(func(w http.ResponseWriter, r *http.Request) {
		if s.device == nil {
			fail(w, 409, "device_not_configured", "Provision a device profile on the server first")
			return
		}
		var q deviceSettingsRequest
		if !decode(w, r, &q) {
			return
		}
		if e := s.validateSettings(q); e != nil {
			fail(w, 400, "invalid_device_settings", e.Error())
			return
		}
		d := s.device
		d.cfgMu.Lock()
		defer d.cfgMu.Unlock()
		pPath := s.providerSettingsPath
		if pPath == "" {
			pPath = filepath.Join(filepath.Dir(d.configPath), "providers.json")
		}
		if !stagedProviderPermits(pPath, q.Provider, q.Model) {
			fail(w, 409, "provider_staged", "Provider or model is unavailable for next restart")
			return
		}
		next := d.cfg
		next.Provider = q.Provider
		next.Model = q.Model
		next.Timezone = q.Timezone
		if q.AlarmTone != nil {
			next.AlarmTone = normalizedStationAlarmTone(*q.AlarmTone)
		}
		if e := atomicDeviceConfig(d.configPath, next); e != nil {
			fail(w, 500, "device_config_storage", "Could not save device settings")
			return
		}
		d.cfg = next
		respond(w, 200, deviceSettingsFrom(next))
	}))
}
