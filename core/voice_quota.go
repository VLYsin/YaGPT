package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coder/websocket"
)

func writeModelState(path, value string) error {
	dir := filepath.Dir(path)
	f, e := os.CreateTemp(dir, ".model-")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if e = f.Chmod(0600); e != nil {
		f.Close()
		return e
	}
	if _, e = f.WriteString(value + "\n"); e != nil {
		f.Close()
		return e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(name, path)
}

// Keep the public result independent of the raw response or close reason.
// In particular, "context deadline exceeded" is not quota exhaustion.
func geminiProbeFailure(code int, reason string) (string, string) {
	reason = strings.ToLower(reason)
	switch {
	case code == 401 || code == 403 || strings.Contains(reason, "unauthenticated") ||
		strings.Contains(reason, "permission_denied") || strings.Contains(reason, "api key") || strings.Contains(reason, "api_key_invalid"):
		return "auth_failed", "Gemini отклонил ключ или доступ к модели."
	case strings.Contains(reason, "quota") || strings.Contains(reason, "resource_exhausted"):
		return "quota_exceeded", "Достигнут лимит Gemini Live. Проверьте квоты в AI Studio."
	case code == 429 || strings.Contains(reason, "rate limit") || strings.Contains(reason, "too many requests"):
		return "rate_limited", "Gemini ограничил запросы. Проверьте частоту и квоту в AI Studio."
	case code == 504 || strings.Contains(reason, "deadline_exceeded") || strings.Contains(reason, "deadline exceeded"):
		return "timeout", "Gemini Live не ответил вовремя."
	default:
		return "error", "Ошибка подключения Gemini Live."
	}
}

func probeGeminiLive(ctx context.Context) map[string]any {
	g := newGeminiVoice()
	out := map[string]any{"model": g.model, "voice": g.voice}
	key, e := g.loadKey()
	if e != nil {
		out["status"] = "not_configured"
		out["message"] = "Ключ Gemini не сохранён."
		return out
	}
	u, e := url.Parse(g.endpoint)
	if e != nil {
		out["status"] = "error"
		out["message"] = "Некорректный адрес Gemini Live."
		return out
	}
	q := u.Query()
	q.Set("key", key)
	u.RawQuery = q.Encode()
	cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	conn, resp, e := websocket.Dial(cctx, u.String(), nil)
	if e != nil {
		switch {
		case resp != nil && (resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 429):
			out["status"], out["message"] = geminiProbeFailure(resp.StatusCode, "")
		case cctx.Err() != nil:
			out["status"], out["message"] = "timeout", "Gemini Live не ответил вовремя."
		default:
			out["status"], out["message"] = "unavailable", "Не удалось подключиться к Gemini Live."
		}
		return out
	}
	defer conn.CloseNow()
	// Probe only the selected audio setup. Never send the conversational
	// instructions, tools, device details or user audio to check availability.
	b, _ := json.Marshal(map[string]any{"setup": map[string]any{
		"model": "models/" + g.model, "generationConfig": g.audioGenerationConfig(),
	}})
	if e = conn.Write(cctx, websocket.MessageText, b); e != nil {
		out["status"] = "unavailable"
		out["message"] = "Не удалось отправить запрос Gemini Live."
		return out
	}
	for {
		typ, msg, e := conn.Read(cctx)
		if e != nil {
			var closeErr websocket.CloseError
			switch {
			case cctx.Err() != nil:
				out["status"], out["message"] = geminiProbeFailure(504, "")
			case errors.As(e, &closeErr):
				out["status"], out["message"] = geminiProbeFailure(0, closeErr.Reason)
			default:
				out["status"], out["message"] = geminiProbeFailure(0, "")
			}
			return out
		}
		if typ != websocket.MessageText && typ != websocket.MessageBinary {
			continue
		}
		var ev geminiSetupEvent
		if json.Unmarshal(msg, &ev) != nil {
			continue
		}
		if ev.Error != nil {
			out["status"], out["message"] = geminiProbeFailure(ev.Error.Code, ev.Error.Status+" "+ev.Error.Message)
			return out
		}
		if ev.complete() {
			out["status"] = "ok"
			out["message"] = "Подключение установлено. Остаток квоты сервис не сообщил."
			return out
		}
	}
}

func probeVoiceBridge(ctx context.Context) map[string]any {
	b := newVoiceBridge()
	out := map[string]any{"enabled": b.enabled, "input_sink": b.inputSink, "output_sink": b.outputSink}
	switch {
	case !b.enabled:
		out["status"] = "not_configured"
		out["message"] = "Голосовой мост ChatGPT выключен (нужен YAGPT_VOICE_BRIDGE=1)."
	case !b.Ready(ctx):
		out["status"] = "not_ready"
		out["message"] = "Нужен открытый браузерный сеанс ChatGPT Voice и виртуальные устройства PulseAudio."
	case b.browserStatus(ctx)["browser_capture"] != true:
		out["status"] = "not_ready"
		out["message"] = "Нет активного захвата виртуального микрофона в выделенном браузере."
	default:
		out["status"] = "bridge_ready"
		out["message"] = "Аудиомост активен. Вход в ChatGPT и остаток квоты не проверялись."
	}
	return out
}

func registerVoiceQuota(s *core, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/voice/models", s.protected(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Type", "application/json")
			return
		}
		g := newGeminiVoice()
		textModels := []string{}
		if geminiReady() {
			if ms, e := geminiModels(r.Context()); e == nil {
				textModels = ms
			}
		}
		if len(textModels) == 0 {
			textModels = []string{geminiDefaultTextModel()}
		}
		respond(w, 200, map[string]any{
			"live_model":  g.model,
			"text_model":  geminiDefaultTextModel(),
			"live_models": []string{"gemini-4-live", "gemini-2.5-flash-native-audio-preview-09-2025", "gemini-live-1"},
			"text_models": textModels,
		})
	}))
	mux.HandleFunc("PUT /v1/voice/models", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			LiveModel string `json:"live_model"`
			TextModel string `json:"text_model"`
		}
		if !decode(w, r, &in) {
			return
		}
		in.LiveModel = strings.TrimSpace(in.LiveModel)
		in.TextModel = strings.TrimSpace(in.TextModel)
		if in.LiveModel != "" && !geminiModelSlug.MatchString(in.LiveModel) {
			fail(w, 400, "invalid_model", "Invalid Gemini Live model name")
			return
		}
		if in.TextModel != "" && !geminiModelSlug.MatchString(in.TextModel) {
			fail(w, 400, "invalid_model", "Invalid Gemini text model name")
			return
		}
		if in.LiveModel != "" {
			if e := writeModelState(filepath.Join(dataDir, "gemini-live-model"), in.LiveModel); e != nil {
				fail(w, 500, "model_save_failed", "Cannot save Gemini Live model")
				return
			}
		}
		if in.TextModel != "" {
			if e := writeModelState(filepath.Join(dataDir, "gemini-text-model"), in.TextModel); e != nil {
				fail(w, 500, "model_save_failed", "Cannot save Gemini text model")
				return
			}
		}
		respond(w, 200, map[string]any{"live_model": newGeminiVoice().model, "text_model": geminiDefaultTextModel()})
	}))
	mux.HandleFunc("GET /v1/voice/quota", s.protected(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Type", "application/json")
			return
		}
		respond(w, 200, map[string]any{
			"gemini":        probeGeminiLive(r.Context()),
			"chatgpt_voice": probeVoiceBridge(r.Context()),
			"checked_at":    time.Now().UTC(),
		})
	}))
}
