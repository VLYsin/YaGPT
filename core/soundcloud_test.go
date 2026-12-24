package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSoundCloudKey(t *testing.T, dir, body string) string {
	t.Helper()
	p := filepath.Join(dir, "soundcloud.json")
	if e := os.WriteFile(p, []byte(body), 0600); e != nil {
		t.Fatal(e)
	}
	return p
}

func TestSoundCloudSearchAndStream(t *testing.T) {
	dir := t.TempDir()
	key := writeSoundCloudKey(t, dir, `{"client_id":"test-client-id"}`)
	svc := newSoundCloudService(key)
	svc.base = "https://api.soundcloud.test"
	svc.allowHost = func(h string) bool { return h == "cf-media.sndcdn.com" }
	svc.client.Transport = musicTransport(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		if q.Get("client_id") != "test-client-id" {
			t.Fatal("missing client_id")
		}
		switch r.URL.Path {
		case "/tracks":
			if q.Get("q") != "test song" || q.Get("limit") != "5" {
				t.Fatal("invalid search query")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`[{"id":123,"title":"Track","duration":12345,"permalink_url":"https://soundcloud.com/a/track","streamable":true,"user":{"username":"Artist"}},{"id":456,"title":"Blocked","streamable":false,"user":{"username":"X"}},{"id":0,"title":"bad"}]`))}, nil
		case "/tracks/123/streams":
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"http_mp3_128_url":"https://cf-media.sndcdn.com/a.mp3?Policy=x&Signature=y","hls_mp3_128_url":"https://cf-hls-media.sndcdn.com/playlist.m3u8"}`))}, nil
		case "/tracks/999/stream":
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://cf-media.sndcdn.com/b.mp3?Policy=z"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
		default:
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
	})
	secret, e := readSoundCloudSecret(key)
	if e != nil || secret.ClientID != "test-client-id" {
		t.Fatal(e, secret)
	}
	out, status, code := svc.search(context.Background(), secret, "test song")
	if code != "" || status != 200 || len(out.Items) != 1 || out.Items[0].ID != "123" || out.Items[0].Artist != "Artist" || out.Items[0].URL != "https://soundcloud.com/a/track" {
		t.Fatal(status, code, out)
	}
	stream, status, code := svc.streamURL(context.Background(), secret, "123")
	if code != "" || status != 200 || stream != "https://cf-media.sndcdn.com/a.mp3?Policy=x&Signature=y" {
		t.Fatal(status, code, stream)
	}
	// Fallback stream resource accepts only an allowed redirect target.
	stream, status, code = svc.streamURL(context.Background(), secret, "999")
	if code != "" || status != 200 || stream != "https://cf-media.sndcdn.com/b.mp3?Policy=z" {
		t.Fatal(status, code, stream)
	}
	if _, status, code = svc.streamURL(context.Background(), secret, "bad-id"); status != 400 || code != "invalid_soundcloud_id" {
		t.Fatal(status, code)
	}
	svc.allowHost = func(string) bool { return false }
	if _, status, code = svc.streamURL(context.Background(), secret, "123"); status == 200 || code == "" {
		t.Fatal("untrusted stream host accepted", status, code)
	}
}

func TestSoundCloudKeyPermissions(t *testing.T) {
	p := writeSoundCloudKey(t, t.TempDir(), `{"client_id":"test-client-id"}`)
	if s, e := readSoundCloudSecret(p); e != nil || s.ClientID != "test-client-id" {
		t.Fatal("read key")
	}
	if e := os.Chmod(p, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e := readSoundCloudSecret(p); e == nil {
		t.Fatal("unsafe permissions accepted")
	}
	if e := os.Symlink(p, p+".link"); e != nil {
		t.Fatal(e)
	}
	if _, e := readSoundCloudSecret(p + ".link"); e == nil {
		t.Fatal("symlink accepted")
	}
}

func TestSoundCloudHTTP(t *testing.T) {
	c := &core{token: "testtoken"}
	dir := t.TempDir()
	key := filepath.Join(dir, "soundcloud.json")
	svc := newSoundCloudService(key)
	svc.base = "https://api.soundcloud.test"
	svc.allowHost = func(h string) bool { return h == "cf-media.sndcdn.com" }
	svc.client.Transport = musicTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/tracks":
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`[{"id":1,"title":"A","streamable":true,"user":{"username":"U"}}]`))}, nil
		case "/tracks/1/streams":
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"http_mp3_128_url":"https://cf-media.sndcdn.com/a.mp3?Policy=x"}`))}, nil
		}
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	c.soundcloud = svc
	mux := http.NewServeMux()
	c.registerSoundCloudWith(mux, svc)
	do := func(method, path, body string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if auth {
			r.Header.Set("Authorization", "Bearer testtoken")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := do("GET", "/v1/soundcloud/status", "", false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	var st struct {
		Configured      bool   `json:"configured"`
		Mode            string `json:"mode"`
		SearchAvailable bool   `json:"search_available"`
		Playback        string `json:"playback"`
	}
	if w := do("GET", "/v1/soundcloud/status", "", true); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &st) != nil || st.Configured || st.Mode != "unconfigured" || st.Playback != "station_direct_stream" {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := do("POST", "/v1/soundcloud/search", `{"query":"a"}`, true); w.Code != 409 {
		t.Fatal("unconfigured search", w.Code)
	}
	if w := do("GET", "/v1/soundcloud/stream/1", "", true); w.Code != 409 {
		t.Fatal("unconfigured stream", w.Code)
	}
	writeSoundCloudKey(t, dir, `{"client_id":"test-client-id"}`)
	if w := do("GET", "/v1/soundcloud/status", "", true); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &st) != nil || !st.Configured || st.Mode != "official_api" || !st.SearchAvailable {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := do("POST", "/v1/soundcloud/search", `{"query":" "}`, true); w.Code != 400 {
		t.Fatal("bad query", w.Code)
	}
	if w := do("POST", "/v1/soundcloud/search", `{"query":"hello"}`, true); w.Code != 200 || !strings.Contains(w.Body.String(), `"id":"1"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := do("GET", "/v1/soundcloud/stream/1", "", true); w.Code != 200 || !strings.Contains(w.Body.String(), "cf-media.sndcdn.com") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := do("GET", "/v1/soundcloud/stream/../x", "", true); w.Code != 400 && w.Code != 404 && w.Code != 307 {
		t.Fatal("path traversal", w.Code)
	}
}

func TestSoundCloudJobValidation(t *testing.T) {
	if !(jobRequest{Operation: "soundcloud_play", SoundCloudID: "123"}).valid() {
		t.Fatal("valid soundcloud job refused")
	}
	for _, p := range []jobRequest{
		{Operation: "soundcloud_play"},
		{Operation: "soundcloud_play", SoundCloudID: "abc"},
		{Operation: "soundcloud_play", SoundCloudID: "123", RadioID: "r"},
		{Operation: "status", SoundCloudID: "123"},
		{Operation: "soundcloud_play", SoundCloudID: "123", Value: new(int)},
	} {
		if p.valid() {
			t.Fatalf("accepted malformed soundcloud job: %+v", p)
		}
	}
}
