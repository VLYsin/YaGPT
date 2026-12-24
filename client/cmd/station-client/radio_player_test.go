package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestRadioOriginsAndPinnedIPs(t *testing.T) {
	for _, s := range []string{"http://radio.example.org/feed", "https://127.0.0.1/feed", "https://host.local/feed", "https://name:password@foo.org/x", "https://foo.org:81/x", "https://foo.org/feed?token=abc", "https://music.youtube.com/x", "https://a.googlevideo.com/v"} {
		if _, e := stationRadioOrigin(s); e == nil {
			t.Fatal(s)
		}
	}
	if h, e := stationRadioOrigin("https://Radio.Example.Org:443/live.mp3"); h != "radio.example.org" || e != nil {
		t.Fatal(h, e)
	}
	for _, s := range []string{"127.0.0.1", "10.0.0.1", "192.0.2.1", "198.18.0.1", "224.0.0.1", "240.0.0.1", "100.64.0.1", "169.254.1.1", "192.168.1.1", "::1"} {
		if radioPublicV4(netip.MustParseAddr(s)) {
			t.Fatal(s)
		}
	}
	if !radioPublicV4(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("public IPv4 refused")
	}
}
func TestRadioStreamNoCredentialsAndNoRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Device-ID") != "" || r.Header.Get("Icy-MetaData") != "0" {
			t.Error("wrong radio headers")
		}
		switch r.URL.Path {
		case "/mp3":
			w.Header().Set("Content-Type", "audio/mpeg")
			io.WriteString(w, "test")
		case "/redirect":
			http.Redirect(w, r, "/mp3", 302)
		default:
			w.Header().Set("Content-Type", "application/x-mpegURL")
			io.WriteString(w, "playlist")
		}
	}))
	defer srv.Close()
	h := radioHTTP("radio.example.org")
	h.Transport = srv.Client().Transport
	for _, s := range []string{"/redirect", "/playlist"} {
		if b, e := openRadio(context.Background(), h, srv.URL+s); e == nil {
			b.Close()
			t.Fatal(s)
		}
	}
	b, e := openRadio(context.Background(), h, srv.URL+"/mp3")
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	raw, _ := io.ReadAll(b)
	if string(raw) != "test" {
		t.Fatal(string(raw))
	}
}
func TestRadioReconnectsOnlyOwnedAndIdle(t *testing.T) {
	p := newOwnedPlayer(t.TempDir())
	idle := true
	p.idle = func() bool { return idle }
	calls := 0
	p.startRadio = func(ctx context.Context, s *stationRadio) (func() error, error) {
		calls++
		return func() error { <-ctx.Done(); return nil }, nil
	}
	if e := p.loadRadio(context.Background(), stationRadio{ID: "test"}); e != nil {
		t.Fatal(e)
	}
	if _, e := p.control(context.Background(), "playback_pause"); e != nil {
		t.Fatal(e)
	}
	if m, _ := p.control(context.Background(), "playback_status"); !strings.Contains(m, "паузе") {
		t.Fatal(m)
	}
	idle = false
	if _, e := p.control(context.Background(), "playback_resume"); e != errPlayerBusy {
		t.Fatal(e)
	}
	idle = true
	if _, e := p.control(context.Background(), "playback_resume"); e != nil {
		t.Fatal(e)
	}
	if _, e := p.control(context.Background(), "playback_stop"); e != nil || calls != 2 {
		t.Fatal(calls, e)
	}
}
