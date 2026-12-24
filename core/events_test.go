package main

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestEventRing(t *testing.T) {
	var s eventStore
	if s.record("secret", "ok", 0, "", "", "") || s.record("turn", "bad", 0, "", "", "") || s.record("tts", "ok", -time.Second, "", "", "") {
		t.Fatal("invalid")
	}
	c, done := s.subscribe()
	defer done()
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				s.record("tts", "ok", time.Hour*30, "device-a", "sk-test-key", "/tmp/test")
				_ = s.page(0, 1)
			}
		}()
	}
	wg.Wait()
	p := s.page(1, 256)
	if len(c) != 1 || !p.Gap || p.Oldest != 545 || p.Latest != 800 || p.Stats["tts.ok"] != 800 || len(p.Items) != 256 {
		t.Fatalf("invalid ring metadata %d %d", p.Oldest, p.Latest)
	}
	for i, e := range p.Items {
		if e.ID != 545+uint64(i) || e.Provider != "" || e.Model != "" || e.Device != "device-a" || e.DurationMS != (24*time.Hour).Milliseconds() {
			t.Fatal(e)
		}
	}
	if !s.page(999, 1).Gap || len(s.page(800, 1).Items) != 0 {
		t.Fatal("wrong cursor handling")
	}
}
func TestEventSubscriberCap(t *testing.T) {
	var s eventStore
	for i := 0; i < eventMaxListeners; i++ {
		_, stop := s.subscribe()
		if stop == nil {
			t.Fatal(i)
		}
		defer stop()
	}
	if c, _ := s.subscribe(); c != nil {
		t.Fatal("over cap")
	}
}
func TestEventHTTP(t *testing.T) {
	var s eventStore
	mux := http.NewServeMux()
	core := testCore(t)
	core.registerEvents(mux, &s)
	for _, tc := range []struct {
		path   string
		auth   bool
		status int
	}{{"", false, 401}, {"", true, 200}, {"?since=-1", true, 400}, {"?limit=0", true, 400}, {"?limit=257", true, 400}, {"?limit=1&limit=2", true, 400}, {"?x=1", true, 400}, {"?since=%zz", true, 400}} {
		r := httptest.NewRequest("GET", "/v1/events"+tc.path, nil)
		if tc.auth {
			r.Header.Set("Authorization", "Bearer "+core.token)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("%s: %d", tc.path, w.Code)
		}
	}
}
func TestEventSSECancellation(t *testing.T) {
	var s eventStore
	s.record("turn", "ok", 0, "", "", "")
	server := httptest.NewServer(http.HandlerFunc(s.serve))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", server.URL, nil)
	req.Header.Set("Accept", "text/event-stream")
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	reader := bufio.NewReader(res.Body)
	for {
		line, e := reader.ReadString('\n')
		if e != nil {
			t.Fatal(e)
		}
		if strings.HasPrefix(line, "data:") {
			break
		}
	}
	cancel()
	_, _ = io.Copy(io.Discard, res.Body)
	for start := time.Now(); ; {
		s.mu.Lock()
		n := len(s.listeners)
		s.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Since(start) > time.Second {
			t.Fatal("listener leaked")
		}
		time.Sleep(time.Millisecond)
	}
}
