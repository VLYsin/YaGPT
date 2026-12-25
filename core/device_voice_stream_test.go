package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type routeVoiceMock struct {
	engine      string
	engineCalls int
	calls       int
}

func (m *routeVoiceMock) Exchange(ctx context.Context, b []byte) ([]byte, error) {
	m.calls++
	return turnWAV(), nil
}
func (m *routeVoiceMock) Ready(context.Context) bool { return true }
func (m *routeVoiceMock) ExchangeWithEngine(ctx context.Context, b []byte, tool voiceToolFunc, engine string) ([]byte, error) {
	m.engineCalls++
	m.engine = engine
	return turnWAV(), nil
}

func TestDeviceChatStreamBridge(t *testing.T) {
	c := testCore(t)
	d := &deviceGateway{}
	cfg := deviceConfig{ID: "station", Provider: "chatgpt", Model: "", Timezone: "UTC"}
	v := &turnVoiceMock{}
	c.voice = v
	h := c.handler()
	run := func(query string, ctx context.Context, payload []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/device/v1/turn-stream"+query, bytes.NewReader(payload)).WithContext(ctx)
		r.Header.Set("X-Device-ID", "station")
		r.Header.Set("Authorization", "Bearer secret")
		w := httptest.NewRecorder()
		d.turnStream(c, h, cfg, w, r)
		return w
	}
	ctx := context.Background()
	for _, opt := range []string{"?execute=true", "?provider=mock", "?session_id=", "?execute=false&execute=false", "?engine=bad", "?engine="} {
		if w := run(opt, ctx, turnWAV()); w.Code != 400 {
			t.Fatalf("%s: %v", opt, w.Code)
		}
	}
	if v.calls != 0 {
		t.Fatal("bridge consumed an invalid request")
	}
	if w := run("", ctx, []byte("bad")); w.Code != 400 {
		t.Fatal(w.Code)
	}
	w := run("?session_id="+strings.Repeat("a", 32), ctx, turnWAV())
	out := w.Body.String()
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") || strings.Count(out, "event: audio") != 1 || strings.Count(out, "event: completed") != 1 || len(w.Header().Get("X-Request-ID")) != 32 {
		t.Fatalf("%d %v %s", w.Code, w.Header(), out)
	}
	v.err = errVoiceBridgeNoSpeech
	if w = run("", ctx, turnWAV()); w.Code != 422 || !strings.Contains(w.Body.String(), "no_speech") {
		t.Fatal(w.Code, w.Body.String())
	}
	v.err = errVoiceBridgeUnavailable
	if w = run("", ctx, turnWAV()); w.Code != 503 {
		t.Fatal(w.Code)
	}
	// An explicit wake engine is passed through and never falls back to Exchange.
	before := v.calls
	if w = run("?engine=gpt", ctx, turnWAV()); w.Code != 503 || v.calls != before {
		t.Fatalf("gpt without engine support: %d calls %d->%d", w.Code, before, v.calls)
	}
	rv := &routeVoiceMock{}
	c.voice = rv
	for _, tc := range []struct{ q, want string }{{"?engine=gpt", "gpt"}, {"?engine=gemini", "gemini"}, {"?engine=chatgpt", "chatgpt"}} {
		w = run(tc.q, ctx, turnWAV())
		if w.Code != 200 || rv.engine != tc.want || rv.engineCalls != 1 {
			t.Fatalf("%s: code=%d engine=%q calls=%d body=%s", tc.q, w.Code, rv.engine, rv.engineCalls, w.Body.String())
		}
		rv.engine, rv.engineCalls = "", 0
	}
	if w = run("", ctx, turnWAV()); w.Code != 200 || rv.engineCalls != 0 || rv.calls != 1 {
		t.Fatalf("auto route: %d engineCalls=%d calls=%d", w.Code, rv.engineCalls, rv.calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if w = run("", ctx, turnWAV()); w.Code != 408 {
		t.Fatal(w.Code)
	}
}
