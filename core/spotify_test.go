package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestSpotifyStagedRoutes(t *testing.T) {
	c := testCore(t)
	mux := http.NewServeMux()
	var calls int
	controller := &spotifyController{installed: func() bool { return true }, gate: make(chan struct{}, 1), run: func(_ context.Context, a []string) error {
		calls++
		if !reflect.DeepEqual(a, []string{"ctl", "pause", "--ws", "127.0.0.1:9090"}) {
			t.Fatal(a)
		}
		return nil
	}}
	c.registerSpotifyWith(mux, controller)
	call := func(method, path, b string, auth bool, n int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/v1/spotify/"+path, strings.NewReader(b))
		if auth {
			r.Header.Set("Authorization", "Bearer "+c.token)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != n {
			t.Fatalf("%s: %d != %d %s", path, w.Code, n, w.Body.String())
		}
		return w.Body.String()
	}
	call("GET", "status", "", false, 401)
	if !strings.Contains(call("GET", "status", "", true, 200), `"mode":"staged"`) {
		t.Fatal("not staged")
	}
	call("POST", "control", `{"operation":"pause"}`, true, 200)
	call("POST", "control", `{"operation":"pause","execute":true}`, true, 409)
	for _, bad := range []string{`{"operation":"play","uri":"https://untrusted"}`, `{"operation":"volume","value":-1}`, `{"operation":"next","value":0}`, `{"operation":"ctl status"}`, `{"operation":"pause","endpoint":"127.0.0.1:4567"}`, `{"operation":"queue_track","uri":"spotify:album:1234567890123456789012"}`} {
		call("POST", "control", bad, true, 400)
	}
	if !strings.Contains(call("POST", "search-link", `{"query":"ab/c?d"}`, true, 200), "ab%2Fc%3Fd") {
		t.Fatal("search URL not escaped")
	}
	if calls != 0 {
		t.Fatal("implicit control")
	}
	controller.enabled = true
	call("POST", "control", `{"operation":"pause","execute":true}`, true, 200)
	controller.gate <- struct{}{}
	call("POST", "control", `{"operation":"pause","execute":true}`, true, 429)
	<-controller.gate
	if calls != 1 {
		t.Fatal(calls)
	}
}
