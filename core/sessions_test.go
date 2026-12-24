package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSessionIsolationAndErase(t *testing.T) {
	st := new(sessionStore)
	if _, e := st.create("d", "p", "m"); e != errSessionDisabled {
		t.Fatal(e)
	}
	st.enabled = true
	a, _ := st.create("d", "p", "m")
	b, _ := st.create("d", "p", "m")
	defer func() { st.mu.Lock(); st.clearLocked(); st.mu.Unlock() }()
	var seen []message
	ask := func(_ context.Context, _, _ string, v []message) (string, error) { seen = v; return "A", nil }
	turn := func(o, id, p, m, q string) error {
		_, e := st.turn(context.Background(), o, id, p, m, q, ask)
		return e
	}
	for _, bad := range [][]string{{"d2", a.ID, "p", "m"}, {"d", a.ID, "p2", "m"}, {"d", a.ID, "p", "m2"}} {
		if e := turn(bad[0], bad[1], bad[2], bad[3], "q"); e != errSessionMissing || len(seen) != 0 {
			t.Fatal("cross scope", e)
		}
	}
	if turn("d", a.ID, "p", "m", "Q1") != nil || turn("d", a.ID, "p", "m", "Q2") != nil || !reflect.DeepEqual(seen, []message{{"user", "Q1"}, {"assistant", "A"}, {"user", "Q2"}}) {
		t.Fatal(seen)
	}
	if turn("d", b.ID, "p", "m", "other") != nil || len(seen) != 1 {
		t.Fatal(seen)
	}
	for i := 0; i < 20; i++ {
		if e := turn("d", a.ID, "p", "m", strings.Repeat("x", 7000)); e != nil {
			t.Fatal(e)
		}
		if validateMessages(seen) != nil {
			t.Fatal("cap")
		}
	}
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, e := st.turn(context.Background(), "d", a.ID, "p", "m", "wait", func(ctx context.Context, _, _ string, _ []message) (string, error) {
			close(started)
			<-ctx.Done()
			return "", ctx.Err()
		})
		done <- e
	}()
	<-started
	if turn("d", a.ID, "p", "m", "busy") != errSessionBusy {
		t.Fatal("concurrent turn")
	}
	st.mu.Lock()
	st.removeLocked(st.items[a.ID])
	st.mu.Unlock()
	select {
	case e := <-done:
		if !errors.Is(e, errSessionMissing) {
			t.Fatal(e)
		}
	case <-time.After(time.Second):
		t.Fatal("delete did not cancel")
	}
}
func TestSessionAdminAPI(t *testing.T) {
	s := &core{token: "test"}
	mux := http.NewServeMux()
	s.registerSessions(mux)
	call := func(method, path, body, key string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	const path = "/v1/sessions"
	if w := call("GET", path, "", "wrong"); w.Code == 200 {
		t.Fatal("no auth")
	}
	payload := `{"owner":"speaker","provider":"mock","model":"mock"}`
	if call("POST", path, payload, "test").Code != 409 || call("PUT", path+"/settings", `{"enabled":true}`, "test").Code != 200 {
		t.Fatal("opt-in")
	}
	w := call("POST", path, payload, "test")
	var a sessionInfo
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &a) != nil || a.ID == "" {
		t.Fatal(w.Body.String())
	}
	if call("DELETE", path+"/"+a.ID, "", "test").Code != 204 || call("DELETE", path+"/"+a.ID, "", "test").Code != 404 {
		t.Fatal("not cleared")
	}
	if call("POST", path, payload, "test").Code != 201 || call("PUT", path+"/settings", `{"enabled":false}`, "test").Code != 200 || strings.Contains(call("GET", path, "", "test").Body.String(), "speaker") {
		t.Fatal("disable retained data")
	}
}
func TestSessionTransportsExactContext(t *testing.T) {
	want := []message{{"user", "Q"}, {"assistant", "A"}, {"user", "next"}}
	p := compatibleProvider{ID: "test", Models: []string{"m"}, BaseURL: "https://synthetic.invalid"}
	for _, mode := range []string{"responses", "compatible"} {
		t.Run(mode, func(t *testing.T) {
			tr := chatRT(func(r *http.Request) (*http.Response, error) {
				h := http.Header{"Content-Type": []string{"application/json"}}
				body := ""
				if r.Method == "GET" {
					body = `{"models":[{"slug":"m","visibility":"list"}]}`
				} else {
					var q struct {
						Input, Messages []message
						Store           bool
					}
					if e := json.NewDecoder(r.Body).Decode(&q); e != nil || q.Store {
						t.Fatal(e)
					}
					if mode == "responses" {
						if !reflect.DeepEqual(q.Input, want) {
							t.Fatal(q.Input)
						}
						h.Set("Content-Type", "text/event-stream")
						body = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"yes\"}\n\ndata: {\"type\":\"response.completed\"}\n\n"
					} else {
						if !reflect.DeepEqual(q.Messages, want) {
							t.Fatal(q.Messages)
						}
						body = `{"choices":[{"message":{"content":"yes"},"finish_reason":"stop"}]}`
					}
				}
				return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			var got string
			var e error
			if mode == "responses" {
				got, e = askChatTransportWithHistory(context.Background(), tr, chatProfile{Model: "m", AccessToken: "synthetic"}, want)
			} else {
				got, e = p.askMessages(context.Background(), tr, "m", want)
			}
			if e != nil || got != "yes" {
				t.Fatal(e, got)
			}
		})
	}
}
