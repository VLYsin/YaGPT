package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"
)

func TestRealtimeVoiceExchangeMock(t *testing.T) {
	for _, schema := range []string{"ga", "legacy"} {
		var mu sync.Mutex
		session := map[string]any{}
		appendCount, commits, responses := 0, 0, 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer test-key" || r.URL.Query().Get("model") != "gpt-realtime" {
				http.Error(w, "auth", 401)
				return
			}
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer c.CloseNow()
			ctx := r.Context()
			writeJSON := func(v any) error {
				b, _ := json.Marshal(v)
				return c.Write(ctx, websocket.MessageText, b)
			}
			for {
				typ, msg, err := c.Read(ctx)
				if err != nil {
					return
				}
				if typ != websocket.MessageText {
					continue
				}
				var ev map[string]any
				if json.Unmarshal(msg, &ev) != nil {
					return
				}
				switch ev["type"] {
				case "session.update":
					mu.Lock()
					if s, ok := ev["session"].(map[string]any); ok {
						session = s
					}
					mu.Unlock()
					_ = writeJSON(map[string]any{"type": "session.updated"})
				case "input_audio_buffer.append":
					mu.Lock()
					appendCount++
					mu.Unlock()
				case "input_audio_buffer.commit":
					mu.Lock()
					commits++
					mu.Unlock()
				case "response.create":
					mu.Lock()
					responses++
					mu.Unlock()
					pcm := make([]byte, 12000)
					for i := 1; i < len(pcm); i += 2 {
						pcm[i] = 0x20
					}
					if writeJSON(map[string]any{"type": "response.audio.delta", "delta": base64.StdEncoding.EncodeToString(pcm)}) != nil {
						return
					}
					if writeJSON(map[string]any{"type": "response.done"}) != nil {
						return
					}
				}
			}
		}))
		defer srv.Close()
		keyFile := filepath.Join(t.TempDir(), "key")
		if err := os.WriteFile(keyFile, []byte("test-key"), 0600); err != nil {
			t.Fatal(err)
		}
		v := &realtimeVoice{
			keyPath: keyFile, endpoint: strings.Replace(srv.URL, "http", "ws", 1),
			model: "gpt-realtime", voice: "marin", schema: schema, instructions: "test",
		}
		if !v.Ready(context.Background()) {
			t.Fatal("realtime engine not ready")
		}
		out, err := v.Exchange(context.Background(), turnWAV())
		if err != nil {
			t.Fatalf("%s: %v", schema, err)
		}
		pcm, rate, err := wavPCM16(out)
		if err != nil || rate != 16000 || len(pcm) == 0 {
			t.Fatalf("%s: invalid reply wav rate=%d len=%d err=%v", schema, rate, len(pcm), err)
		}
		mu.Lock()
		if appendCount == 0 || commits != 1 || responses != 1 || len(session) == 0 {
			t.Fatalf("%s: events append=%d commits=%d responses=%d session=%v", schema, appendCount, commits, responses, session)
		}
		if schema == "ga" && session["output_modalities"] == nil {
			t.Fatal("ga schema missing output_modalities")
		}
		if schema == "legacy" && session["input_audio_format"] != "pcm16" {
			t.Fatal("legacy schema missing input_audio_format")
		}
		mu.Unlock()
	}
}

func TestRealtimeVoiceNotConfigured(t *testing.T) {
	v := &realtimeVoice{
		keyPath: filepath.Join(t.TempDir(), "missing"), endpoint: "wss://example.invalid/v1/realtime",
		model: "gpt-realtime", voice: "marin", schema: "ga",
	}
	if v.Ready(context.Background()) {
		t.Fatal("missing key reported ready")
	}
	if _, err := v.Exchange(context.Background(), turnWAV()); err != errRealtimeNotConfigured {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestResamplePCM16(t *testing.T) {
	in := make([]byte, 3200)
	up := resamplePCM16(in, 16000, 24000)
	if len(up) != 4800 {
		t.Fatalf("up len %d", len(up))
	}
	down := resamplePCM16(up, 24000, 16000)
	if len(down) != 3200 {
		t.Fatalf("down len %d", len(down))
	}
}
