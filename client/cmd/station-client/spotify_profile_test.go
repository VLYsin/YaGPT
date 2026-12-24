package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestStationSpotifyCLI(t *testing.T) {
	good := `{"device_id":"test","mode":"staged","adapter":"spotifyd","audio_output":"station","settings":{"name":"Станция","bitrate":160,"volume":0},"apply":false,"account_verified":false}`
	response := good
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/device/v1/spotify-profile" || r.Header.Get("X-Device-ID") != "test" || r.Header.Get("Authorization") != "Bearer testtoken" {
			t.Error("wrong request")
		}
		w.Write([]byte(response))
	}))
	defer h.Close()
	c := client{base: h.URL + "/device/v1", http: h.Client(), cfg: config{ID: "test", Token: "testtoken", StateDir: t.TempDir()}}
	p := filepath.Join(c.cfg.StateDir, "spotify-staged.json")
	ctx := context.Background()
	if c.readSpotifyProfile(ctx, nil) != nil {
		t.Fatal("read")
	}
	if _, e := os.Stat(p); !os.IsNotExist(e) {
		t.Fatal("unexpected write")
	}
	if c.readSpotifyProfile(ctx, []string{"--stage"}) != nil {
		t.Fatal("stage")
	}
	orig, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0600 {
		t.Fatal("wrong mode")
	}
	for _, bad := range []string{strings.Replace(good, "test", "wrong", 1), strings.Replace(good, "false", "true", 1), strings.Replace(good, `"apply":false,`, "", 1), strings.Replace(good, `"volume":0`, `"volume":101`, 1), strings.Replace(good, `"volume":0`, `"volume":0,"token":"x"`, 1)} {
		response = bad
		if c.readSpotifyProfile(ctx, []string{"--stage"}) == nil {
			t.Fatal("accepted invalid")
		}
	}
	b, _ := os.ReadFile(p)
	if string(b) != string(orig) {
		t.Fatal("invalid input mutated saved profile")
	}
}

func TestSpotifyProfileHeartbeat(t *testing.T) {
	good := `{"device_id":"test","mode":"staged","adapter":"spotifyd","audio_output":"station","settings":{"name":"Станция","bitrate":160,"volume":0},"apply":false,"account_verified":false}`
	var calls atomic.Int32
	var missing atomic.Bool
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if missing.Load() {
			w.WriteHeader(404)
			return
		}
		w.Write([]byte(good))
	}))
	defer h.Close()
	c := client{base: h.URL + "/device/v1", http: h.Client(), cfg: config{ID: "test", Token: "testtoken", StateDir: t.TempDir()}}
	p := filepath.Join(c.cfg.StateDir, "spotify-staged.json")
	ctx := context.Background()
	now := time.Now()
	var poll spotifyProfilePoll
	poll.heartbeat(ctx, &c, now, false)
	poll.wg.Wait()
	if calls.Load() != 0 {
		t.Fatal("offline requests")
	}
	poll.heartbeat(ctx, &c, now, true)
	poll.wg.Wait()
	first, e := os.Stat(p)
	if e != nil {
		t.Fatal(e)
	}
	poll.heartbeat(ctx, &c, now.Add(time.Second), true)
	poll.wg.Wait()
	if calls.Load() != 1 {
		t.Fatal("not throttled")
	}
	poll.heartbeat(ctx, &c, now.Add(30*time.Second), true)
	poll.wg.Wait()
	second, e := os.Stat(p)
	if e != nil || !os.SameFile(first, second) || calls.Load() != 2 {
		t.Fatal("unchanged cache rewritten")
	}
	missing.Store(true)
	poll.heartbeat(ctx, &c, now.Add(time.Minute), true)
	poll.wg.Wait()
	second, e = os.Stat(p)
	if e != nil || !os.SameFile(first, second) || calls.Load() != 3 {
		t.Fatal("404 disturbed cache")
	}
}
