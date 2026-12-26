package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHomeAssistantAnnouncementScope(t *testing.T) {
	s := announcementCore(t)
	old := dataDir
	dataDir = t.TempDir()
	t.Cleanup(func() { dataDir = old })
	dir := filepath.Join(dataDir, "secrets")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "ha-announce-token")
	write := func(token string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(token+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const route = "/v1/ha/announce"
	const body = `{"text":"тест","volume":17}`
	token, other := strings.Repeat("c", 64), strings.Repeat("d", 64)
	handler := s.handler()
	request := func(method, path, key, payload string, code int) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(payload))
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != code || len(key) > 0 && strings.Contains(w.Body.String(), key) {
			t.Fatalf("%s %s: got %d expected %d or leaked credential", method, path, w.Code, code)
		}
	}
	request("POST", route, "", body, 401)
	request("POST", route, s.token, body, 401)
	for _, invalid := range []string{"bad", strings.Repeat("x", 64), s.token, s.device.cfg.Token} {
		write(invalid)
		request("POST", route, invalid, body, 401)
	}
	write(token)
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	request("POST", route, token, body, 401)
	if err := os.Chmod(file, 0600); err != nil {
		t.Fatal(err)
	}
	request("POST", route, token, body, 200)
	for _, path := range []string{"/v1/device/jobs", "/v1/announce", "/v1/tts", "/v1/ha/action"} {
		request("POST", path, token, body, 401)
	}
	request("GET", "/v1/status", token, "", 401)
	request("POST", route, token, `{"text":"тест","operation":"listen"}`, 400)
	write(other)
	request("POST", route, token, body, 401)
	request("POST", route, other, body, 200)
	s.registry = &deviceRegistry{records: []extraRecord{{Digest: tokenDigest(other)}}}
	request("POST", route, other, body, 401)
	if len(s.jobQueue.rows) != 2 {
		t.Fatalf("jobs=%d", len(s.jobQueue.rows))
	}
	if err := os.Rename(file, file+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file+"-old", file); err != nil {
		t.Fatal(err)
	}
	s.limiter = newAuthLimiter(1, time.Minute)
	request("POST", route, other, body, 401)
	request("POST", route, other, body, 429)
}
