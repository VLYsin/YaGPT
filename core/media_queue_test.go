package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestMediaQueueLifecycle(t *testing.T) {
	s := testCore(t)
	path := filepath.Join(t.TempDir(), "playlists.json")
	var posts atomic.Int32
	var reject atomic.Bool
	newMux := func() *http.ServeMux {
		m := http.NewServeMux()
		s.registerQueueStore(m, &queueStorage{path: path})
		m.HandleFunc("GET /v1/radio/{id}", func(w http.ResponseWriter, r *http.Request) {
			id := r.PathValue("id")
			if id == "missing" {
				w.WriteHeader(404)
				return
			}
			respond(w, 200, radioEntry{id, "Радио", "https://stream.example.com/live.mp3"})
		})
		m.HandleFunc("POST /v1/device/jobs", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+s.token {
				t.Error("wrong token")
			}
			var j jobRequest
			if json.NewDecoder(r.Body).Decode(&j) != nil || j.Operation != "radio_play" || j.RadioID == "" || !j.valid() {
				t.Error("bad job")
			}
			if reject.Load() {
				w.WriteHeader(429)
				return
			}
			posts.Add(1)
			w.WriteHeader(201)
		})
		return m
	}
	mux := newMux()
	req := func(method, path, b string, auth bool, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(b))
		if auth {
			r.Header.Set("Authorization", "Bearer "+s.token)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s %s => %d (%s), want %d", method, path, w.Code, w.Body.String(), want)
		}
		return w.Body.String()
	}
	const act = "/v1/media/queue/action"
	req("GET", "/v1/playlists", "", false, 401)
	req("PUT", "/v1/playlists/a", `{"name":"Дом","tracks":[{"kind":"radio","id":"https://radio.example.com/path"}]}`, true, 400)
	req("PUT", "/v1/playlists/a", `{"name":"Дом","tracks":[{"kind":"radio","id":"one"},{"kind":"radio","id":"two"}]}`, true, 204)
	st, e := os.Stat(path)
	if e != nil || st.Mode().Perm() != 0600 {
		t.Fatal(st, e)
	}
	orig, _ := os.ReadFile(path)
	out, ok := s.queueVoiceCommand(context.Background(), mux, "Включи плейлист дом!", false)
	if !ok || out.Executed || out.Action["playlist"] != "a" {
		t.Fatal(out)
	}
	after, _ := os.ReadFile(path)
	if string(orig) != string(after) || posts.Load() != 0 {
		t.Fatal("preview was not read-only")
	}
	req("POST", act, `{"operation":"play","playlist":"a","execute":true}`, true, 200)
	if posts.Load() != 1 {
		t.Fatal(posts.Load())
	}
	reject.Store(true)
	req("POST", act, `{"operation":"next","execute":true}`, true, 429)
	reject.Store(false)
	mux = newMux()
	if v := req("GET", "/v1/media/queue", "", true, 200); !strings.Contains(v, `"id":"one"`) {
		t.Fatal(v)
	}
	req("POST", act, `{"operation":"next","execute":true}`, true, 200)
	req("POST", act, `{"operation":"next","execute":true}`, true, 409)
	v := req("POST", act, `{"operation":"mode","shuffle":true,"repeat":"all","execute":true}`, true, 200)
	if !strings.Contains(v, `"id":"two"`) {
		t.Fatal(v)
	}
	const n = 20
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); req("POST", act, `{"operation":"next","execute":true}`, true, 200) }()
	}
	wg.Wait()
	v = req("GET", "/v1/media/queue", "", true, 200)
	if !strings.Contains(v, `"id":"two"`) || posts.Load() != 2+n {
		t.Fatal(v, posts.Load())
	}
	req("PUT", "/v1/playlists/b", `{"name":"Дом","tracks":[{"kind":"radio","id":"missing"}]}`, true, 204)
	out, _ = s.queueVoiceCommand(context.Background(), mux, "включи плейлист Дом", true)
	if out.Executed || !strings.Contains(out.Text, "Несколько") {
		t.Fatal(out)
	}
	req("POST", act, `{"operation":"play","playlist":"b","execute":true}`, true, 409)
	out, _ = s.queueVoiceCommand(context.Background(), mux, "предыдущий трек", true)
	if !out.Executed {
		t.Fatal(out)
	}
	req("DELETE", "/v1/playlists/a", "", true, 204)
	req("POST", act, `{"operation":"play","execute":true}`, true, 409)
	req("POST", act, `{"operation":"drop","execute":true}`, true, 400)
	if e := os.WriteFile(path, []byte("broken"), 0600); e != nil {
		t.Fatal(e)
	}
	req("DELETE", "/v1/playlists/b", "", true, 500)
	if f, _ := os.ReadFile(path); string(f) != "broken" {
		t.Fatal("overwritten")
	}
}
func TestMediaQueueDeterministicShuffle(t *testing.T) {
	f := queueFile{Lists: map[string]namedPlaylist{"a": {Name: "List", Tracks: []queueTrack{{"radio", "a"}, {"radio", "b"}, {"radio", "c"}, {"radio", "d"}, {"radio", "e"}}}}, Cursor: queueCursor{Playlist: "a", Index: 2, Repeat: "off"}}
	yes := true
	d, c := queuePlan(f, queueAction{Operation: "mode", Shuffle: &yes})
	if c != 200 || d.Track.ID != "c" {
		t.Fatal(d)
	}
	f.Cursor = d.Cursor
	d1, _ := queuePlan(f, queueAction{Operation: "play"})
	d2, _ := queuePlan(f, queueAction{Operation: "play", Execute: true})
	if d1.Cursor != d2.Cursor || *d1.Track != *d2.Track {
		t.Fatal("preview mismatch")
	}
}
