package main

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestJobWaitSignalsAndIsolation(t *testing.T) {
	q := newDeviceJobQueue("")
	q.loaded = true
	var s jobWaitState
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := func(id string) <-chan *httptest.ResponseRecorder {
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			w := httptest.NewRecorder()
			s.serve(q, w, httptest.NewRequest("GET", "/device/v1/jobs?wait_ms=5000", nil).WithContext(ctx), id)
			done <- w
		}()
		return done
	}
	a, b := start("a"), start("b")
	deadline := time.Now().Add(time.Second)
	for {
		q.mu.Lock()
		n := len(s.clients)
		q.mu.Unlock()
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("registration timeout")
		}
		time.Sleep(time.Millisecond)
	}
	w := httptest.NewRecorder()
	s.serve(q, w, httptest.NewRequest("GET", "/?wait_ms=10", nil), "a")
	if w.Code != 429 {
		t.Fatal(w.Code)
	}
	q.mu.Lock()
	rows := []stationJob{{ID: "test-job", DeviceID: "a", Status: "queued", Expires: time.Now().Add(time.Hour)}}
	s.notifyLocked(q.rows, rows)
	q.rows = rows
	q.mu.Unlock()
	select {
	case v := <-a:
		if v.Code != 200 || !strings.Contains(v.Body.String(), "test-job") {
			t.Fatal(v.Body.String())
		}
	case <-time.After(time.Second):
		t.Fatal("lost wake")
	}
	select {
	case <-b:
		t.Fatal("foreign job woke b")
	default:
	}
	cancel()
	select {
	case <-b:
	case <-time.After(time.Second):
		t.Fatal("cancellation stuck")
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(s.clients) != 0 {
		t.Fatal("waiters leaked")
	}
}
func TestJobWaitRetryAndExpiry(t *testing.T) {
	q := newDeviceJobQueue("")
	q.loaded = true
	n := time.Now()
	q.rows = []stationJob{{ID: "later", DeviceID: "a", Status: "queued", Expires: n.Add(time.Hour), RetryAfter: n.Add(25 * time.Millisecond)}, {ID: "expired", DeviceID: "a", Status: "queued", Expires: n}}
	var s jobWaitState
	w := httptest.NewRecorder()
	s.serve(q, w, httptest.NewRequest("GET", "/?wait_ms=300", nil), "a")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "later") || strings.Contains(w.Body.String(), "expired") || time.Now().Before(q.rows[0].RetryAfter) {
		t.Fatal(w.Body.String())
	}
	for _, p := range []string{"-1", "10001", "1.5", "", "1&wait_ms=2"} {
		w = httptest.NewRecorder()
		s.serve(q, w, httptest.NewRequest("GET", "/?wait_ms="+p, nil), "a")
		if w.Code != 400 {
			t.Fatalf("%q status %d", p, w.Code)
		}
	}
	w = httptest.NewRecorder()
	s.serve(q, w, httptest.NewRequest("GET", "/?wait_ms=5", nil), "b")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "[]") {
		t.Fatal(w.Body.String())
	}
}
