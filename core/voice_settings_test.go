package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// No real provider credentials, browser profile or device are used.
func voiceSettingsFixture(t *testing.T, upstream http.Handler) *core {
	t.Helper()
	previous := dataDir
	dataDir = t.TempDir()
	t.Cleanup(func() { dataDir = previous })
	api := httptest.NewServer(upstream)
	t.Cleanup(api.Close)
	key := filepath.Join(dataDir, "secrets", "gemini-api-key")
	if err := writeGeminiKey(key, "private-fixture-key"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YAGPT_GEMINI_KEY_FILE", key)
	t.Setenv("YAGPT_GEMINI_WS_URL", "ws"+strings.TrimPrefix(api.URL, "http")+"/live")
	t.Setenv("YAGPT_GEMINI_API_URL", api.URL)
	t.Setenv("YAGPT_GEMINI_MODEL", "")
	t.Setenv("YAGPT_GEMINI_TEXT_MODEL", "")
	t.Setenv("YAGPT_GEMINI_INSTRUCTIONS", "private-fixture-prompt")
	t.Setenv("YAGPT_VOICE_BRIDGE", "0")
	t.Setenv("YAGPT_TTS_ENGINE", "off")
	t.Setenv("YAGPT_VOICE_ENGINE", "gemini_live")
	c := testCore(t)
	c.voice = newVoiceRouter()
	return c
}

func TestVoiceSettingsLocalOnly(t *testing.T) {
	var hits atomic.Int32
	c := voiceSettingsFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		respond(w, 200, map[string]any{"models": []map[string]any{{"name": "models/manual", "supportedGenerationMethods": []string{"generateContent"}}}})
	}))
	if w := call(c, "PUT", "/v1/voice/models", `{"live_model":"voice-test","text_model":"text-test"}`, true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	w := call(c, "GET", "/v1/voice/gemini/status", "", true)
	var cfg struct {
		Model     string
		TextModel string `json:"text_model"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &cfg) != nil || cfg.Model != "voice-test" || cfg.TextModel != "text-test" || strings.Contains(w.Body.String(), "private-fixture") {
		t.Error("local status must provide both effective models, not the credential")
	}
	for _, path := range []string{"/v1/voice/quota", "/v1/voice/models"} {
		w := call(c, "HEAD", path, "", true)
		if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("unexpected HEAD for %s", path)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("local settings and HEAD contacted provider %d times", hits.Load())
	}
	for _, path := range []string{"/v1/models?provider=gemini", "/v1/voice/models"} {
		if w := call(c, "GET", path, "", true); w.Code != 200 || !strings.Contains(w.Body.String(), `"manual"`) {
			t.Errorf("catalog unavailable via %s", path)
		}
	}
	if hits.Load() != 2 {
		t.Error("expected exactly two explicit catalog calls")
	}
}

func TestGeminiSetupRequiresAcknowledgement(t *testing.T) {
	for _, v := range []string{"null", "false", `"ok"`, "[]"} {
		t.Run(v, func(t *testing.T) {
			var audio atomic.Bool
			c := voiceSettingsFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.CloseNow()
				ctx, cancel := context.WithTimeout(r.Context(), time.Second)
				defer cancel()
				if _, _, err = conn.Read(ctx); err != nil {
					return
				}
				_ = conn.Write(ctx, websocket.MessageBinary, []byte(`{"setupComplete":`+v+`}`))
				// Explicit rejection must arrive before any microphone data.
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"error":{"code":403,"status":"PERMISSION_DENIED"}}`))
				if _, msg, err := conn.Read(ctx); err == nil && strings.Contains(string(msg), "realtimeInput") {
					audio.Store(true)
				}
			}))
			w := call(c, "GET", "/v1/voice/quota", "", true)
			if !strings.Contains(w.Body.String(), `"auth_failed"`) {
				t.Error("malformed setup marked as accepted")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if _, err := newGeminiVoice().exchangeOnce(ctx, turnWAV(), nil); err != errGeminiNotConfigured {
				t.Error("voice exchange did not reject setup")
			}
			if audio.Load() {
				t.Error("sent audio without a valid setup")
			}
		})
	}
}

func TestVoiceSettingsBrowser(t *testing.T) {
	if os.Getenv("YAGPT_BROWSER_TEST") != "1" {
		t.Skip("explicit isolated browser test")
	}
	var catalog, live atomic.Int32
	c := voiceSettingsFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			catalog.Add(1)
			respond(w, 200, map[string]any{"models": []map[string]any{{"name": "models/fixture-text", "supportedGenerationMethods": []string{"generateContent"}}}})
		case "/live":
			live.Add(1)
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.CloseNow()
			_, msg, err := conn.Read(r.Context())
			if err != nil || strings.Contains(string(msg), "private-fixture") || strings.Contains(string(msg), "systemInstruction") || strings.Contains(string(msg), "tools") {
				t.Error("unexpected probe payload")
				return
			}
			_ = conn.Write(r.Context(), websocket.MessageBinary, []byte(`{"setupComplete":{}}`))
		default:
			t.Error("unexpected provider route")
			w.WriteHeader(404)
		}
	}))
	srv := httptest.NewServer(c.handler())
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "scripts/voice-settings-ui.js", srv.URL, t.TempDir())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("voice UI: %v\n%s", err, out)
	}
	if live.Load() != 1 || catalog.Load() != 1 {
		t.Errorf("wanted one manual request each; live=%d catalog=%d", live.Load(), catalog.Load())
	}
}
