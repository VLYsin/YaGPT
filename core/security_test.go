package main

import (
	"compress/gzip"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSecurityHeadersAndCSP(t *testing.T) {
	c := testCore(t)
	w := call(c, "GET", "/ui/", "", false)
	if w.Code != 200 {
		t.Fatalf("ui: %d", w.Code)
	}
	for header, want := range map[string]string{
		"X-Content-Type-Options":       "nosniff",
		"Referrer-Policy":              "no-referrer",
		"X-Frame-Options":              "DENY",
		"Cross-Origin-Opener-Policy":   "same-origin",
		"Cross-Origin-Resource-Policy": "same-origin",
		"Cache-Control":                "no-cache",
	} {
		if got := w.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "script-src 'self'") {
		t.Fatalf("weak CSP: %q", csp)
	}
	api := call(c, "GET", "/v1/status", "", true)
	if api.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("api cache-control: %q", api.Header().Get("Cache-Control"))
	}
	if api.Header().Get("Content-Security-Policy") != "" {
		t.Fatal("CSP applied to API")
	}
}

func TestStaticGzip(t *testing.T) {
	c := testCore(t)
	r := httptest.NewRequest("GET", "/ui/style.css", nil)
	r.Header.Set("Accept-Encoding", "gzip")
	w := httptest.NewRecorder()
	c.handler().ServeHTTP(w, r)
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(w.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("gzip response: %d %v", w.Code, w.Header())
	}
	zr, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(zr)
	_ = zr.Close()
	if err != nil || len(body) == 0 || !strings.Contains(string(body), ":root") {
		t.Fatalf("gzip body: len=%d err=%v", len(body), err)
	}
	plain := call(c, "GET", "/ui/style.css", "", false)
	if plain.Header().Get("Content-Encoding") != "" || plain.Body.Len() == 0 {
		t.Fatal("plain response must not be gzip")
	}
}

func TestAuthRateLimit(t *testing.T) {
	c := testCore(t)
	c.limiter = newAuthLimiter(2, time.Minute)
	for i := 0; i < 2; i++ {
		if w := call(c, "GET", "/v1/status", "", false); w.Code != 401 {
			t.Fatalf("attempt %d: %d", i, w.Code)
		}
	}
	if w := call(c, "GET", "/v1/status", "", false); w.Code != 429 {
		t.Fatalf("expected 429, got %d", w.Code)
	}
	if w := call(c, "GET", "/v1/status", "", true); w.Code != 200 {
		t.Fatalf("valid token blocked: %d", w.Code)
	}
}
