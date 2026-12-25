package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestYouTubeRangeStream(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789abcdef"), (2<<20)/16+7)
	tooBig := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rng := r.Header.Get("Range")
		if rng == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var start, end int64
		if _, e := fmt.Sscanf(rng, "bytes=%d-%d", &start, &end); e != nil || start < 0 || end < start {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if end-start+1 > 1<<20 {
			tooBig = true
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if start >= int64(len(data)) {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		if end >= int64(len(data)) {
			end = int64(len(data)) - 1
		}
		chunk := data[start : end+1]
		w.Header().Set("Content-Type", "audio/mp4")
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
		w.WriteHeader(http.StatusPartialContent)
		w.Write(chunk)
	}))
	defer srv.Close()
	body, e := openYouTubeStream(context.Background(), youtubeStreamSource{URL: srv.URL + "/videoplayback?expire=1&sig=a,b", Client: func(string) (*http.Client, error) { return srv.Client(), nil }})
	if e != nil {
		t.Fatal(e)
	}
	got, e := io.ReadAll(body)
	body.Close()
	if e != nil {
		t.Fatal(e)
	}
	if tooBig || len(got) != len(data) || string(got) != string(data) {
		t.Fatalf("tooBig=%v len=%d want=%d", tooBig, len(got), len(data))
	}
	// A full GET (no Range) is rejected by googlevideo: the reader must fail cleanly.
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer srv2.Close()
	if b, e := openYouTubeStream(context.Background(), youtubeStreamSource{URL: srv2.URL + "/videoplayback?x=1", Client: func(string) (*http.Client, error) { return srv2.Client(), nil }}); e == nil {
		b.Close()
		t.Fatal("403 stream accepted")
	}
	if !youtubeIDOK("xtxjm7ciwmc") || youtubeIDOK("bad") || youtubeIDOK("xtxjm7ciwmc1") {
		t.Fatal("youtube id validation")
	}
}

func TestGoogleVideoOriginValidation(t *testing.T) {
	valid := "https://rr2---sn-4g5ednkl.googlevideo.com/videoplayback?expire=1&sig=abc%2Fd&sparams=expire,sig"
	if h, e := stationStreamOrigin(valid); e != nil || !strings.HasSuffix(h, ".googlevideo.com") {
		t.Fatal(h, e)
	}
	for _, s := range []string{
		"https://googlevideo.com.evil.example/videoplayback?x=1",
		"https://rr1.googlevideo.com/videoplayback",
		"https://rr1.googlevideo.com/videoplayback?bad query",
	} {
		if _, e := stationStreamOrigin(s); e == nil {
			t.Fatal("accepted", s)
		}
	}
}

func TestYouTubeRangeRefresh(t *testing.T) {
	data := bytes.Repeat([]byte("abcdefghij012345"), (2<<20)/15+3)
	serve := func(w http.ResponseWriter, r *http.Request, allowAfterFirst bool) {
		var start, end int64
		rng := r.Header.Get("Range")
		if _, e := fmt.Sscanf(rng, "bytes=%d-%d", &start, &end); e != nil || end-start+1 > 1<<20 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if start >= 1<<20 && !allowAfterFirst {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if end >= int64(len(data)) {
			end = int64(len(data)) - 1
		}
		w.Header().Set("Content-Type", "audio/mp4")
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
		w.WriteHeader(http.StatusPartialContent)
		w.Write(data[start : end+1])
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allow := r.URL.Query().Get("fresh") == "1"
		serve(w, r, allow)
	}))
	defer srv.Close()
	refreshed := 0
	body, e := openYouTubeStream(context.Background(), youtubeStreamSource{
		URL:    srv.URL + "/videoplayback?old=1",
		Client: func(string) (*http.Client, error) { return srv.Client(), nil },
		Refresh: func(ctx context.Context) (string, error) {
			refreshed++
			return srv.URL + "/videoplayback?fresh=1", nil
		},
	})
	if e != nil {
		t.Fatal(e)
	}
	got, e := io.ReadAll(body)
	body.Close()
	if e != nil {
		t.Fatal(e)
	}
	if refreshed == 0 || len(got) != len(data) || string(got) != string(data) {
		t.Fatalf("refreshed=%d len=%d want=%d", refreshed, len(got), len(data))
	}
}
