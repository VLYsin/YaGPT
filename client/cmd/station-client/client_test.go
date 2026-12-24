package main

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPinnedTransport(t *testing.T) {
	token := strings.Repeat("a", 64)
	var called atomic.Int32
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("X-Device-ID") != "mini2" {
			t.Error("auth")
		}
		w.Write([]byte(`{"status":"ready","id":"mini2","version":"test","provider":"mock"}`))
	}))
	defer s.Close()
	cert, e := x509.ParseCertificate(s.TLS.Certificates[0].Certificate[0])
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(t.TempDir(), "cert.pem")
	if e = os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}), 0600); e != nil {
		t.Fatal(e)
	}
	c, e := newClient(config{Server: s.URL, ID: "mini2", Token: token, Certificate: path})
	if e != nil {
		t.Fatal(e)
	}
	h, e := c.status(context.Background())
	if e != nil || h.Provider != "mock" || called.Load() != 1 {
		t.Fatal(h, e, called.Load())
	}
	if _, e = newClient(config{Server: "http://localhost:80", Certificate: path}); e == nil {
		t.Fatal("plaintext accepted")
	}
}
func TestMuteCancellation(t *testing.T) {
	var m atomic.Bool
	m.Store(true)
	ctx, cancel, e := muteGuard(context.Background(), m.Load)
	if e != nil {
		t.Fatal(e)
	}
	defer cancel()
	m.Store(false)
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("mute failed to cancel")
	}
	if _, _, e = muteGuard(context.Background(), m.Load); e == nil {
		t.Fatal("muted capture permitted")
	}
}
func TestAlarmCache(t *testing.T) {
	old := alarmCache{Alarms: []scheduledAlarm{{ID: "a", DueAt: "2026-12-22T12:00:00Z", Played: true}}}
	next := mergeCache(old, []scheduledAlarm{{ID: "a", DueAt: "2026-12-22T12:00:00Z"}, {ID: "a", DueAt: "2026-12-23T12:00:00Z"}, {ID: "b", Acknowledged: true}})
	if len(next.Alarms) != 2 || !next.Alarms[0].Played || next.Alarms[1].Played {
		t.Fatal(next)
	}
	p := filepath.Join(t.TempDir(), "alarm.json")
	if e := saveCache(p, next); e != nil {
		t.Fatal(e)
	}
	if len(loadCache(p).Alarms) != 2 {
		t.Fatal("persistence")
	}
	if !validWAV(alarmWAV(), false) {
		t.Fatal("beep WAV invalid")
	}
}
func TestAudioLock(t *testing.T) {
	d := t.TempDir()
	unlock, e := audioLock(d)
	if e != nil {
		t.Fatal(e)
	}
	if unlock2, e := audioLock(d); e == nil {
		unlock2()
		t.Fatal("double lock")
	}
	unlock()
	unlock, e = audioLock(d)
	if e != nil {
		t.Fatal(e)
	}
	unlock()
}
