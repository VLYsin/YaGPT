package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type musicTransport func(*http.Request) (*http.Response, error)

func (f musicTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestMusicSearchAndOpenLocal(t *testing.T) {
	c := &core{token: "testtoken"}
	m := newMusicService(filepath.Join(t.TempDir(), "absent"))
	m.client.Transport = musicTransport(func(*http.Request) (*http.Response, error) { t.Fatal("unexpected outbound request"); return nil, nil })
	mux := http.NewServeMux()
	c.registerMusicService(mux, m)
	for _, tc := range []struct {
		method, path, body string
		auth               bool
		want               int
	}{
		{"GET", "/v1/music/status", "", false, 401}, {"GET", "/v1/music/status", "", true, 200},
		{"POST", "/v1/music/search", `{"query":"рок & джаз"}`, true, 200}, {"POST", "/v1/music/search", `{"query":"  "}`, true, 400},
		{"POST", "/v1/music/open", `{"video_id":"Abc_DeFg-01"}`, true, 200}, {"POST", "/v1/music/open", `{"video_id":"http://example.test/"}`, true, 400},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		if tc.auth {
			r.Header.Set("Authorization", "Bearer testtoken")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatal(tc.path, w.Code, w.Body.String())
		}
		if tc.path == "/v1/music/search" && tc.want == 200 {
			var v musicSearchResult
			if json.Unmarshal(w.Body.Bytes(), &v) != nil {
				t.Fatal("invalid result")
			}
			u, e := url.Parse(v.SearchURL)
			if e != nil || u.Host != "music.youtube.com" || u.Query().Get("q") != "рок & джаз" || v.Mode != "links" || len(v.Items) != 0 {
				t.Fatal(v)
			}
		}
	}
}
func TestMusicDataSearch(t *testing.T) {
	m := newMusicService("")
	m.client.Transport = musicTransport(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		if r.URL.Host != "youtube.googleapis.com" || r.URL.Path != "/youtube/v3/search" || q.Get("videoCategoryId") != "10" || q.Get("key") != "" || r.Header.Get("X-Goog-Api-Key") != "dummy" || q.Get("q") != "музыка" {
			t.Fatal("invalid upstream request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"items":[{"id":{"videoId":"Abc_DeFg-01"},"snippet":{"title":"A &amp; B","channelTitle":"channel"}},{"id":{"videoId":"invalid"},"snippet":{"title":"bad"}}]}`))}, nil
	})
	out, status, _ := m.search(context.Background(), "dummy", "музыка")
	if status != 200 || len(out.Items) != 1 || out.Items[0].Title != "A & B" || out.Items[0].URL != "https://music.youtube.com/watch?v=Abc_DeFg-01" {
		t.Fatal(status, out)
	}
	m.client.Transport = musicTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader("private upstream body"))}, nil
	})
	_, status, code := m.search(context.Background(), "dummy", "rock")
	if status != 429 || code != "music_quota" {
		t.Fatal(status, code)
	}
}
func TestMusicKeyPermissions(t *testing.T) {
	p := filepath.Join(t.TempDir(), "key")
	if e := os.WriteFile(p, []byte("dummy\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if k, e := readMusicKey(p); e != nil || k != "dummy" {
		t.Fatal("read key")
	}
	if e := os.Chmod(p, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e := readMusicKey(p); e == nil {
		t.Fatal("unsafe permissions accepted")
	}
	if e := os.Symlink(p, p+".link"); e != nil {
		t.Fatal(e)
	}
	if _, e := readMusicKey(p + ".link"); e == nil {
		t.Fatal("symlink accepted")
	}
}
func TestMusicForbiddenQuota(t *testing.T) {
	for reason, want := range map[string]int{"quotaExceeded": 429, "rateLimitExceeded": 429, "forbidden": 502} {
		m := newMusicService("")
		m.client.Transport = musicTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader(`{"error":{"errors":[{"reason":"` + reason + `"}]}}`))}, nil
		})
		_, status, _ := m.search(context.Background(), "dummy", "test")
		if status != want {
			t.Fatal(reason, status)
		}
	}
}
