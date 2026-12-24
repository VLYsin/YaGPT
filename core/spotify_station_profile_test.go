package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStationSpotifyProfileEntryPoints(t *testing.T) {
	s := testCore(t)
	path := filepath.Join(t.TempDir(), "device.json")
	secret := strings.Repeat("c", 64)
	s.device = &deviceGateway{cfg: deviceConfig{ID: "speaker", Token: secret, Provider: "mock", Timezone: "UTC"}, configPath: path}
	const endpoint = "/v1/spotify/station-profile"
	for _, tc := range []struct {
		method, body string
		auth         bool
		status       int
	}{
		{"GET", "", false, 401}, {"GET", "", true, 200}, {"PUT", `{"name":"Станция","bitrate":160,"volume":0}`, true, 200}, {"PUT", `{"name":"Station","bitrate":160,"volume":101}`, true, 400}, {"PUT", `{"name":"Station","bitrate":160,"volume":0,"token":"not accepted"}`, true, 400}, {"PUT", `{"name":"Station","bitrate":160,"volume":0,"apply":true}`, true, 400},
	} {
		w := call(s, tc.method, endpoint, tc.body, tc.auth)
		if w.Code != tc.status || strings.Contains(w.Body.String(), secret) {
			t.Fatalf("%s: %d", tc.method, w.Code)
		}
	}
	d, e := loadDevice(path, s)
	if e != nil || d.cfg.Spotify.Name != "Станция" || d.cfg.Spotify.Volume != 0 {
		t.Fatal("persistence", e)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatal("unsafe mode")
	}
	for _, id := range []string{"wrong", "speaker"} {
		r := httptest.NewRequest("GET", "/device/v1/spotify-profile", nil)
		r.Header.Set("X-Device-ID", id)
		r.Header.Set("Authorization", "Bearer "+secret)
		w := httptest.NewRecorder()
		d.handler(s, s.handler()).ServeHTTP(w, r)
		if id == "wrong" && w.Code != 401 || id == "speaker" && (w.Code != 200 || !strings.Contains(w.Body.String(), `"apply":false`) || !strings.Contains(w.Body.String(), "Станция") || strings.Contains(w.Body.String(), secret)) {
			t.Fatal("device view")
		}
	}
}
