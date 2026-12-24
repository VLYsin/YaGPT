package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestStreamChatDeltaBeforeTerminal(t *testing.T) {
	for _, responses := range []bool{false, true} {
		r, w := io.Pipe()
		emitted := make(chan string, 1)
		result := make(chan error, 1)
		go func() {
			_, e := readDeltaStream(context.Background(), r, responses, func(v string) error { emitted <- v; return nil })
			result <- e
		}()
		delta, terminal := `{"choices":[{"delta":{"content":"Привет"}}]}`, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
		if responses {
			delta = `{"type":"response.output_text.delta","delta":"Привет"}`
			terminal = "data: {\"type\":\"response.completed\"}\n\n"
		}
		if _, e := io.WriteString(w, "data: "+delta+"\n\n"); e != nil {
			t.Fatal(e)
		}
		select {
		case got := <-emitted:
			if got != "Привет" {
				t.Fatal(got)
			}
		case <-time.After(time.Second):
			t.Fatal("buffered until completion")
		}
		if _, e := io.WriteString(w, terminal); e != nil {
			t.Fatal(e)
		}
		if e := <-result; e != nil {
			t.Fatal(e)
		}
		r.Close()
		w.Close()
	}
}
func TestStreamChatIncomplete(t *testing.T) {
	for _, raw := range []string{"", "data: [DONE]\n\n", "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n", "data: {\"error\":{\"message\":\"secret\"}}\n\n", "data: " + strings.Repeat("x", 257<<10) + "\n\n"} {
		_, e := readDeltaStream(context.Background(), strings.NewReader(raw), false, func(string) error { return nil })
		if !errors.Is(e, errChatStream) {
			t.Fatal(e)
		}
	}
	cancelErr := errors.New("cancel write")
	_, e := readDeltaStream(context.Background(), strings.NewReader("data: {\"type\":\"response.output_text.delta\",\"delta\":\"text\"}\n\n"), true, func(string) error { return cancelErr })
	if !errors.Is(e, cancelErr) {
		t.Fatal(e)
	}
}

type streamTransport func(*http.Request) (*http.Response, error)

func (f streamTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestStreamChatTransport(t *testing.T) {
	tr := streamTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://provider.test/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test" || r.Header.Get("Accept") != "text/event-stream" {
			t.Fatal("wrong request")
		}
		raw := "data: {\"choices\":[{\"delta\":{\"content\":\"abc\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream; charset=utf-8"}}, Body: io.NopCloser(strings.NewReader(raw))}, nil
	})
	out, e := upstreamChatStream(context.Background(), tr, "https://provider.test/v1/chat/completions", "test", map[string]bool{"stream": true}, false, func(string) error { return nil })
	if e != nil || out != "abc" {
		t.Fatal(out, e)
	}
}
func TestStreamChatRoute(t *testing.T) {
	c := testCore(t)
	mux := http.NewServeMux()
	c.registerStreamChat(mux)
	call := func(body string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/v1/chat/stream", strings.NewReader(body))
		if auth {
			r.Header.Set("Authorization", "Bearer "+c.token)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	body := `{"provider":"mock","model":"mock","text":"test"}`
	if w := call(body, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := call(`{"provider":"mock","text":"q"}`, true); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := call(body, true); w.Code != 200 || !w.Flushed || strings.Count(w.Body.String(), "event: delta") != 3 || strings.Count(w.Body.String(), "event: completed") != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call(`{"provider":"mock","model":"mock","session_id":"abc","text":"q"}`, true); w.Code == 200 {
		t.Fatal("lost session")
	}
	c.busy <- struct{}{}
	if w := call(body, true); w.Code != 429 {
		t.Fatal(w.Code)
	}
	<-c.busy
}
