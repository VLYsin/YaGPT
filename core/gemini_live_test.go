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

func TestGeminiLiveExchangeMock(t *testing.T) {
	var mu sync.Mutex
	var setup map[string]any
	audioChunks, streamEnd := 0, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != "test-key" {
			http.Error(w, "auth", 401)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		write := func(v any) error {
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
			if s, ok := ev["setup"].(map[string]any); ok {
				mu.Lock()
				setup = s
				mu.Unlock()
				_ = write(map[string]any{"setupComplete": map[string]any{}})
				continue
			}
			if ri, ok := ev["realtimeInput"].(map[string]any); ok {
				if _, ok := ri["audio"]; ok {
					mu.Lock()
					audioChunks++
					mu.Unlock()
				}
				if v, ok := ri["audioStreamEnd"].(bool); ok && v {
					mu.Lock()
					streamEnd = true
					mu.Unlock()
					pcm := make([]byte, 12000)
					for i := 1; i < len(pcm); i += 2 {
						pcm[i] = 0x20
					}
					_ = write(map[string]any{"serverContent": map[string]any{
						"modelTurn": map[string]any{"parts": []any{map[string]any{"inlineData": map[string]any{
							"mimeType": "audio/pcm;rate=24000", "data": base64.StdEncoding.EncodeToString(pcm),
						}}}},
						"turnComplete": true,
					}})
				}
			}
		}
	}))
	defer srv.Close()
	keyFile := filepath.Join(t.TempDir(), "gemini-key")
	if err := os.WriteFile(keyFile, []byte("test-key"), 0600); err != nil {
		t.Fatal(err)
	}
	g := &geminiVoice{
		keyPath: keyFile, endpoint: strings.Replace(srv.URL, "http", "ws", 1),
		model: "gemini-live-1", voice: "Puck", instructions: "test",
	}
	if !g.Ready(context.Background()) {
		t.Fatal("gemini engine not ready")
	}
	out, err := g.Exchange(context.Background(), turnWAV())
	if err != nil {
		t.Fatal(err)
	}
	pcm, rate, err := wavPCM16(out)
	if err != nil || rate != 16000 || len(pcm) == 0 {
		t.Fatalf("invalid reply wav rate=%d len=%d err=%v", rate, len(pcm), err)
	}
	mu.Lock()
	defer mu.Unlock()
	if audioChunks == 0 || !streamEnd || len(setup) == 0 {
		t.Fatalf("events audio=%d end=%v setup=%v", audioChunks, streamEnd, setup)
	}
	if setup["model"] != "models/gemini-live-1" {
		t.Fatalf("model: %v", setup["model"])
	}
	gc, _ := setup["generationConfig"].(map[string]any)
	sc, _ := gc["speechConfig"].(map[string]any)
	vc, _ := sc["voiceConfig"].(map[string]any)
	pv, _ := vc["prebuiltVoiceConfig"].(map[string]any)
	if pv["voiceName"] != "Puck" {
		t.Fatalf("voice: %v", pv)
	}
}

func TestGeminiVoiceNotConfigured(t *testing.T) {
	g := &geminiVoice{keyPath: filepath.Join(t.TempDir(), "missing"), endpoint: "wss://example.invalid", model: "gemini-live-1", voice: "Puck"}
	if g.Ready(context.Background()) {
		t.Fatal("missing key reported ready")
	}
	if _, err := g.Exchange(context.Background(), turnWAV()); err != errGeminiNotConfigured {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestGeminiKeyFileAndRouter(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "secrets", "gemini-api-key")
	if err := writeGeminiKey(keyFile, "short"); err == nil {
		t.Fatal("short key accepted")
	}
	if err := writeGeminiKey(keyFile, "AIza-test-key-12345"); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(keyFile)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("key perms: %v %v", st, err)
	}
	t.Setenv("YAGPT_GEMINI_KEY_FILE", keyFile)
	t.Setenv("YAGPT_REALTIME_KEY_FILE", filepath.Join(dir, "missing-openai"))
	missingOpenAI := newRealtimeVoice()
	if missingOpenAI.Ready(context.Background()) {
		t.Fatal("unexpected openai key")
	}
	r := newVoiceRouter()
	eng := r.pick(context.Background())
	if _, ok := eng.(*geminiVoice); !ok {
		t.Fatalf("expected gemini engine, got %T", eng)
	}
	if voiceModeName(r) != "gemini_live" {
		t.Fatalf("mode: %s", voiceModeName(r))
	}
	if err := os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}
	eng = r.pick(context.Background())
	if _, ok := eng.(*voiceBridge); !ok {
		t.Fatalf("expected bridge fallback, got %T", eng)
	}
}

func TestGeminiKeyEndpoints(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "secrets", "gemini-api-key")
	t.Setenv("YAGPT_GEMINI_KEY_FILE", keyFile)
	c := testCore(t)
	w := call(c, "PUT", "/v1/voice/gemini/key", `{"api_key":"AIza-test-key-12345"}`, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"configured":true`) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "AIza-test-key-12345") {
		t.Fatal("key leaked in response")
	}
	st, err := os.Stat(keyFile)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("key perms: %v %v", st, err)
	}
	w = call(c, "GET", "/v1/voice/gemini/status", "", true)
	if w.Code != 200 || strings.Contains(w.Body.String(), "AIza-test-key-12345") {
		t.Fatalf("status: %d %s", w.Code, w.Body.String())
	}
	w = call(c, "DELETE", "/v1/voice/gemini/key", "", true)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	if _, err = os.Stat(keyFile); !os.IsNotExist(err) {
		t.Fatalf("key file still exists: %v", err)
	}
}

func TestGeminiLiveRetryAfterNoResponse(t *testing.T) {
	var mu sync.Mutex
	models := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		model := ""
		write := func(v any) {
			b, _ := json.Marshal(v)
			_ = c.Write(ctx, websocket.MessageText, b)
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
			if st, ok := ev["setup"].(map[string]any); ok {
				model, _ = st["model"].(string)
				mu.Lock()
				models = append(models, model)
				mu.Unlock()
				write(map[string]any{"setupComplete": map[string]any{}})
				continue
			}
			if ri, ok := ev["realtimeInput"].(map[string]any); ok {
				if v, ok := ri["audioStreamEnd"].(bool); ok && v {
					if strings.Contains(model, "fallback") {
						pcm := make([]byte, 12000)
						for i := 1; i < len(pcm); i += 2 {
							pcm[i] = 0x20
						}
						write(map[string]any{"serverContent": map[string]any{
							"modelTurn": map[string]any{"parts": []any{map[string]any{"inlineData": map[string]any{
								"mimeType": "audio/pcm;rate=24000", "data": base64.StdEncoding.EncodeToString(pcm),
							}}}},
							"turnComplete": true,
						}})
						return
					}
					// Primary model accepts the audio but never replies.
				}
			}
		}
	}))
	defer srv.Close()
	keyFile := filepath.Join(t.TempDir(), "gemini-key")
	if err := os.WriteFile(keyFile, []byte("test-key"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YAGPT_GEMINI_FIRST_TIMEOUT_MS", "120")
	t.Setenv("YAGPT_GEMINI_FALLBACK_MODEL", "fallback-live")
	g := &geminiVoice{
		keyPath: keyFile, endpoint: strings.Replace(srv.URL, "http", "ws", 1),
		model: "primary-live", voice: "Puck", instructions: "test",
	}
	out, err := g.Exchange(context.Background(), turnWAV())
	if err != nil {
		t.Fatalf("retry exchange failed: %v", err)
	}
	if pcm, rate, err := wavPCM16(out); err != nil || rate != 16000 || len(pcm) == 0 {
		t.Fatalf("invalid reply wav rate=%d len=%d err=%v", rate, len(pcm), err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(models) != 2 || models[0] != "models/primary-live" || models[1] != "models/fallback-live" {
		t.Fatalf("models: %v", models)
	}
}
