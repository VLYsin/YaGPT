package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRadioURL(t *testing.T) {
	for _, s := range []string{"http://stream.example.com/live", "https://127.0.0.1/a", "https://[::1]/a", "https://a.local/a", "https://user:pass@stream.example.com/a", "https://stream.example.com:8443/path", "https://stream.example.com/%0a", "https://stream.example.com/a;echo", "https://stream.example.com/test?key=secret", "https://stream.example.com/a\r\nb"} {
		if validRadio(radioEntry{"one", "Радио", s}) {
			t.Errorf("accepted invalid %q", s)
		}
	}
	if !validRadio(radioEntry{"one", "Радио", "https://stream.example.com:443/live.mp3"}) {
		t.Fatal("valid URL rejected")
	}
}
func TestRadioCRUD(t *testing.T) {
	path := filepath.Join(t.TempDir(), "radio.json")
	s := testCore(t)
	newMux := func() *http.ServeMux {
		m := http.NewServeMux()
		s.registerRadioStore(m, &radioStore{path: path})
		return m
	}
	mux := newMux()
	req := func(method, path, body string, auth bool, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if auth {
			r.Header.Set("Authorization", "Bearer "+s.token)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s => %d (%s), want %d", method, path, w.Code, w.Body.String(), want)
		}
		return w.Body.String()
	}
	entry := `{"id":"demo","label":"Радио","url":"https://radio.example.com/live"}`
	req("PUT", "/v1/radio", entry, false, 401)
	req("PUT", "/v1/radio", entry, true, 200)
	mux = newMux()
	if got := req("GET", "/v1/radio/demo", "", true, 200); !strings.Contains(got, "Радио") {
		t.Fatal(got)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0600 {
		t.Fatal("state permissions", err)
	}
	req("DELETE", "/v1/radio/demo", "", true, 204)
	req("GET", "/v1/radio/demo", "", true, 404)
	if got := req("GET", "/v1/radio", "", true, 200); !strings.Contains(got, `"entries":[]`) {
		t.Fatal(got)
	}
	if err = os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	req("PUT", "/v1/radio", entry, true, 500)
	b, _ := os.ReadFile(path)
	if string(b) != "broken" {
		t.Fatal("overwrote corrupted catalog")
	}
}
