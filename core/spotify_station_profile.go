package main

import (
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

type stationSpotifyProfile struct {
	Name    string `json:"name"`
	Volume  int    `json:"volume"`
	Bitrate int    `json:"bitrate"`
}

func (p stationSpotifyProfile) valid() bool {
	if len(p.Name) == 0 || utf8.RuneCountInString(p.Name) > 48 || strings.TrimSpace(p.Name) != p.Name || p.Volume < 0 || p.Volume > 100 || (p.Bitrate != 96 && p.Bitrate != 160 && p.Bitrate != 320) {
		return false
	}
	for _, r := range p.Name {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(" -_.", r)) {
			return false
		}
	}
	return true
}
func stationSpotifyView(c deviceConfig) map[string]any {
	p := stationSpotifyProfile{"YaGPT Station", 30, 160}
	if c.Spotify != nil && c.Spotify.valid() {
		p = *c.Spotify
	}
	return map[string]any{"device_id": c.ID, "mode": "staged", "adapter": "spotifyd", "audio_output": "station", "settings": p, "account_verified": false, "apply": false}
}
func (s *core) registerStationSpotify(m *http.ServeMux) {
	const path = "/v1/spotify/station-profile"
	for _, method := range []string{"GET", "PUT"} {
		m.HandleFunc(method+" "+path, s.protected(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			d := s.device
			if d == nil {
				fail(w, 409, "no_station", "Station profile not provisioned")
				return
			}
			if r.Method == "GET" {
				respond(w, 200, stationSpotifyView(d.snapshot()))
				return
			}
			var input struct {
				Name    string `json:"name"`
				Volume  *int   `json:"volume"`
				Bitrate int    `json:"bitrate"`
			}
			if !decode(w, r, &input) {
				return
			}
			p := stationSpotifyProfile{Name: input.Name, Bitrate: input.Bitrate}
			if input.Volume != nil {
				p.Volume = *input.Volume
			}
			if input.Volume == nil || !p.valid() {
				fail(w, 400, "invalid_spotify_profile", "Invalid station name, volume or bitrate")
				return
			}
			d.cfgMu.Lock()
			defer d.cfgMu.Unlock()
			next := d.cfg
			next.Spotify = &p
			if err := atomicDeviceConfig(d.configPath, next); err != nil {
				fail(w, 500, "spotify_profile_storage", "Could not save station profile")
				return
			}
			d.cfg = next
			respond(w, 200, stationSpotifyView(next))
		}))
	}
}
