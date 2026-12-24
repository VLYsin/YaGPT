package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPorts(t *testing.T) {
	p := map[string][]port{"8080/tcp": {{"127.0.0.1", "18780"}}, "8443/tcp": {{"10.0.0.10", "18781"}}, "1455/tcp": {{"127.0.0.1", "1455"}}}
	if !portsOK(p) {
		t.Fatal("valid")
	}
	p["8080/tcp"] = append(p["8080/tcp"], port{"::", "18780"})
	if portsOK(p) {
		t.Fatal("extra wildcard")
	}
	p["8080/tcp"] = p["8080/tcp"][:1]
	p["1455/tcp"] = []port{{"0.0.0.0", "1455"}}
	if portsOK(p) {
		t.Fatal("public OAuth")
	}
}
func TestMode(t *testing.T) {
	d := t.TempDir()
	f := filepath.Join(d, "f")
	if err := os.WriteFile(f, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if !safeFile(f) {
		t.Fatal("private")
	}
	os.Symlink(f, f+".link")
	if safeFile(f + ".link") {
		t.Fatal("symlink")
	}
	os.Chmod(f, 0644)
	if safeFile(f) {
		t.Fatal("public")
	}
}

type round func(*http.Request) (*http.Response, error)

func (f round) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestProbe(t *testing.T) {
	c := &http.Client{Transport: round(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer synthetic" || r.Method != "GET" {
			t.Fatal("auth")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"ready","version":"0.5.0","client_connected":true}`)), Header: http.Header{}}, nil
	})}
	s, ok := probe(c, "http://127.0.0.1:18780", "/v1/status", "synthetic")
	if !ok || s.Status != "ready" || !s.Connected {
		t.Fatal(s)
	}
}
