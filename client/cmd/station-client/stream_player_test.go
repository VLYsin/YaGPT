package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStreamURLValidation(t *testing.T) {
	valid := "https://cf-media.sndcdn.com/abc.mp3?Policy=abc%2Fdef&Signature=xyz~1&Key-Pair-Id=K"
	if h, e := stationStreamOrigin(valid); e != nil || h != "cf-media.sndcdn.com" {
		t.Fatal(h, e)
	}
	if h, e := stationStreamOrigin("https://soundcloud.com/track.mp3?x=1"); e != nil || h != "soundcloud.com" {
		t.Fatal(h, e)
	}
	for _, s := range []string{
		"http://cf-media.sndcdn.com/a.mp3",
		"https://evil.example.com/a.mp3",
		"https://cf-media.sndcdn.com.evil.example/a.mp3",
		"https://user:pass@cf-media.sndcdn.com/a.mp3",
		"https://cf-media.sndcdn.com/a.mp3#frag",
		"https://cf-media.sndcdn.com/../secret",
		"https://localhost/a.mp3",
		"https://cf-media.sndcdn.com/",
		"https://cf-media.sndcdn.com/a.mp3?bad query",
	} {
		if _, e := stationStreamOrigin(s); e == nil {
			t.Fatal("accepted", s)
		}
	}
	if soundCloudIDOK("123") != true || soundCloudIDOK("12a") || soundCloudIDOK("") {
		t.Fatal("soundcloud id validation")
	}
}

func TestSoundCloudStreamHeadersAndNoRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Device-ID") != "" || r.Header.Get("Icy-MetaData") != "0" {
			t.Error("wrong stream headers")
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
	h := radioHTTP("cf-media.sndcdn.com")
	h.Transport = srv.Client().Transport
	for _, s := range []string{"/redirect", "/playlist"} {
		if b, e := openSoundCloudStream(context.Background(), h, srv.URL+s); e == nil {
			b.Close()
			t.Fatal(s)
		}
	}
	b, e := openSoundCloudStream(context.Background(), h, srv.URL+"/mp3?Policy=a&Signature=b")
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	raw, _ := io.ReadAll(b)
	if string(raw) != "test" {
		t.Fatal(string(raw))
	}
}
