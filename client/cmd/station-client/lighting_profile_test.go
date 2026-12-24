package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestStagedLightingValidation(t *testing.T) {
	b := []byte(`{"profile":{"effect":"solid","colors":["ffffff","ffffff","ffffff","ffffff","ffffff","ffffff"],"brightness":50,"clock_brightness":35,"when":"speaking"},"staged_only":true,"applied":false,"station_switched":false}`)
	var p stagedLighting
	if json.Unmarshal(b, &p) != nil || !p.valid() {
		t.Fatal("valid staging rejected")
	}
	p.Applied = true
	if p.valid() {
		t.Fatal("active configuration accepted")
	}
	p.Applied = false
	p.Profile.Colors[2] = "../../bad"
	if p.valid() {
		t.Fatal("invalid color accepted")
	}
}

func TestLightingHeartbeatStagesWithoutHardware(t *testing.T) {
	good := `{"profile":{"effect":"solid","colors":["ffffff","ffffff","ffffff","ffffff","ffffff","ffffff"],"brightness":73,"clock_brightness":25,"when":"speaking"},"staged_only":true,"applied":false,"station_switched":false,"runtime":"pending"}`
	var calls atomic.Int32
	var unavailable atomic.Bool
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.Path != "/device/v1/lighting-profile" {
			t.Error("wrong request")
		}
		if unavailable.Load() {
			w.WriteHeader(404)
			return
		}
		w.Write([]byte(good))
	}))
	defer h.Close()
	c := client{base: h.URL + "/device/v1", http: h.Client(), cfg: config{ID: "test", Token: "fixture", StateDir: t.TempDir()}}
	now := time.Now()
	var p lightingProfilePoll
	ctx := context.Background()
	path := filepath.Join(c.cfg.StateDir, "lighting-staged.json")
	p.heartbeat(ctx, &c, now, false, false, "UTC")
	p.wg.Wait()
	if calls.Load() != 0 {
		t.Fatal("offline fetch")
	}
	p.heartbeat(ctx, &c, now, true, false, "UTC")
	p.wg.Wait()
	first, e := os.Stat(path)
	if e != nil || first.Mode().Perm() != 0600 {
		t.Fatal("missing private cache", e)
	}
	if v := c.lighting.Load(); v == nil || v.State != "staged" || len(v.Digest) != 64 {
		t.Fatal("unconfirmed stage")
	}
	p.heartbeat(ctx, &c, now.Add(time.Second), true, false, "UTC")
	p.wg.Wait()
	if calls.Load() != 1 {
		t.Fatal("not throttled")
	}
	p.heartbeat(ctx, &c, now.Add(10*time.Second), true, false, "UTC")
	p.wg.Wait()
	second, e := os.Stat(path)
	if e != nil || !os.SameFile(first, second) {
		t.Fatal("unchanged profile rewrite")
	}
	unavailable.Store(true)
	p.heartbeat(ctx, &c, now.Add(20*time.Second), true, false, "UTC")
	p.wg.Wait()
	second, e = os.Stat(path)
	if e != nil || !os.SameFile(first, second) || c.lighting.Load() != nil {
		t.Fatal("offline status or old profile mishandled")
	}
}

func TestStandaloneClockTimeZone(t *testing.T) {
	t.Setenv("ZONEINFO", filepath.Join(t.TempDir(), "unavailable"))
	now := time.Date(2026, 12, 23, 12, 5, 0, 0, time.UTC)
	for zone, want := range map[string]string{"Europe/Moscow": "1505", "Asia/Yekaterinburg": "1705", "Europe/Berlin": "1305"} {
		actual, err := clockText(now, zone)
		if err != nil || actual != want {
			t.Fatalf("%s: %q, %v; want %q", zone, actual, err, want)
		}
	}
	if _, err := clockText(now, "Unknown/Zone"); err == nil {
		t.Fatal("invalid zone accepted")
	}
}
