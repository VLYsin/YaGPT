package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// Simulate a repeated function call followed by connection loss, after the
// server already committed the action. Neither event authorizes a second call.
func TestGeminiLostResponseNeverRepeatsTool(t *testing.T) {
	var sessions, executed atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		sessions.Add(1)
		defer conn.CloseNow()
		ctx := r.Context()
		for {
			_, msg, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var req map[string]any
			if json.Unmarshal(msg, &req) != nil {
				return
			}
			if req["setup"] != nil {
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"setupComplete":{}}`))
			} else if ri, ok := req["realtimeInput"].(map[string]any); ok && ri["audioStreamEnd"] == true {
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"toolCall":{"functionCalls":[{"id":"timer-a","name":"set_timer","args":{"seconds":30}},{"id":"timer-a","name":"set_timer","args":{"seconds":30}}]}}`))
			} else if req["toolResponse"] != nil {
				return
			}
		}
	}))
	defer srv.Close()
	key := filepath.Join(t.TempDir(), "test-key")
	if err := os.WriteFile(key, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	g := &geminiVoice{keyPath: key, endpoint: strings.Replace(srv.URL, "http", "ws", 1), model: "fixture", voice: "Puck", instructions: "test"}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	_, err := g.ExchangeWithTools(ctx, turnWAV(), func(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
		executed.Add(1)
		return map[string]any{"ok": true}, nil
	})
	if err == nil || sessions.Load() != 1 || executed.Load() != 1 {
		t.Fatalf("sessions=%d executions=%d error=%v", sessions.Load(), executed.Load(), err)
	}
}

func TestToolReplayBoundaries(t *testing.T) {
	var calls geminiToolCalls
	invocations := 0
	run := func(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
		invocations++
		return nil, errors.New("result of committed operation lost")
	}
	ctx := context.Background()
	for _, id := range []string{"known", ""} {
		for _, raw := range []string{`{"seconds":30,"title":"fixture"}`, `{"title":"fixture","seconds":30}`} {
			var args map[string]any
			if err := json.Unmarshal([]byte(raw), &args); err != nil {
				t.Fatal(err)
			}
			resp, err := calls.response(ctx, run, id, "set_timer", args)
			if err != nil || resp["response"].(map[string]any)["error"] != "tool_failed" {
				t.Fatalf("cached tool failure missing: %v", err)
			}
		}
	}
	for _, tc := range []struct {
		id, name string
		args     map[string]any
	}{
		{"known", "set_timer", map[string]any{"seconds": 1}},
		{"known", "set_alarm", map[string]any{"seconds": 30, "title": "fixture"}},
		{strings.Repeat("x", 257), "set_timer", nil},
		{"huge", "set_timer", map[string]any{"title": strings.Repeat("x", 16385)}},
	} {
		if _, err := calls.response(ctx, run, tc.id, tc.name, tc.args); err == nil {
			t.Error("unsafe call accepted")
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := calls.response(cancelled, run, "cancelled", "set_timer", nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled call: %v", err)
	}
	for calls.count < maxGeminiCalls {
		if _, err := calls.response(ctx, nil, "", "preview", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := calls.response(ctx, run, "over", "set_timer", nil); err == nil || invocations != 2 {
		t.Errorf("over limit: %v, executions=%d", err, invocations)
	}
}

type executionProbe struct {
	fakeVoice
	tools bool
}

func (p *executionProbe) ExchangeWithEngine(ctx context.Context, b []byte, tool voiceToolFunc, engine string) ([]byte, error) {
	p.tools = tool != nil
	return turnWAV(), nil
}

func TestDeviceVoiceProvider(t *testing.T) {
	for _, tc := range []struct {
		voice        voiceEngine
		engine, want string
	}{
		{&voiceBridge{}, "", "chatgpt_voice"},
		{&realtimeVoice{}, "", "realtime_api"},
		{&geminiVoice{}, "", "gemini_live"},
		{&geminiVoice{}, "gpt", "chatgpt_voice"},
		{&realtimeVoice{}, "gemini", "gemini_live"},
	} {
		if got := deviceVoiceProvider(tc.voice, tc.engine); got != tc.want {
			t.Errorf("%T / %s: got %s, want %s", tc.voice, tc.engine, got, tc.want)
		}
	}
}

func TestVoicePreviewDoesNotGrantTools(t *testing.T) {
	s := announcementCore(t)
	p := &executionProbe{}
	s.voice = p
	for _, tc := range []struct {
		path  string
		tools bool
	}{
		{"turn?engine=gemini", false},
		{"turn?engine=gemini&execute=false", false},
		{"turn-stream?engine=gemini&execute=false", false},
		{"turn?engine=gemini&execute=true", true},
		{"turn?engine=gemini&execute=true&session_id=" + strings.Repeat("a", 32), true},
	} {
		p.tools = !tc.tools
		w := postAudio(t, s, tc.path)
		if w.Code != 200 || p.tools != tc.tools {
			t.Errorf("%s: status=%d tools=%t", tc.path, w.Code, p.tools)
		}
	}
}
