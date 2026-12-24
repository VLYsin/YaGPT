package main

import (
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestTelemetryStore(t *testing.T) {
	var s telemetryStore
	send := func(body string) (int, bool) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/device/v1/heartbeat", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		ok := s.accept(w, r)
		return w.Code, ok
	}
	valid := `{"client_version":"0.3.0","uptime_s":12,"mic_muted":false,"rss_kib":333}`
	if _, ok := send(valid); !ok {
		t.Fatal("valid rejected")
	}
	v := s.latest()
	if v.LastChecked.IsZero() || *v.Muted || *v.RSS != 333 || v.Busy != nil {
		t.Fatal(v)
	}
	for _, bad := range []string{`{}`, `[]`, `{"client_version":"token-value"}`, valid + "{}", `{"client_version":"1.0.0","client_version":"1.2.0"}`, `{"client_version":"1.0.0","device_id":"foreign"}`, `{"client_version":"1.2.0","rss_kib":-1}`, `{"client_version":"1.2.0","uptime_s":99999999999}`, `{"client_version":"1.2.0","mic_muted":null}`, strings.Repeat("x", 1025)} {
		if code, ok := send(bad); ok || code < 400 || s.latest() != v {
			t.Fatal("invalid accepted or replaced previous sample")
		}
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); send(valid); _ = s.latest() }()
	}
	wg.Wait()
}
