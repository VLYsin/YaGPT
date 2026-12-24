package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDialogGrantIsOneShotAndFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		status           int
	}{{"stateless", `{"mode":"stateless"}`, "dialog", 200}, {"bound", `{"id":"0123456789abcdef0123456789abcdef"}`, "dialog:0123456789abcdef0123456789abcdef", 201}, {"revoked", `{"error":{"code":"session_unavailable"}}`, "", 404}, {"bad", `{"mode":"anything"}`, "", 200}} {
		t.Run(tc.name, func(t *testing.T) {
			n := 0
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n++
				if r.URL.Path != "/dialog-sessions" || r.Method != "POST" {
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer s.Close()
			c := &client{cfg: config{ID: "mini", Token: "fixture", StateDir: t.TempDir()}, http: s.Client(), base: s.URL}
			var triggered string
			r := &jobRunner{c: c, parent: context.Background(), onlineSince: time.Now().Add(-time.Second), trigger: func(_ context.Context, op string) error { triggered = op; return nil }}
			job := stationJob{ID: strings.Repeat("a", 32), DeviceID: "mini", Operation: "dialog", Created: time.Now(), Expires: time.Now().Add(8 * time.Second)}
			_, err := r.perform(context.Background(), job)
			if n != 1 || triggered != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("n=%d op=%q error=%v", n, triggered, err)
			}
		})
	}
}
