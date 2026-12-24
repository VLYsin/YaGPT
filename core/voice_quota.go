package main

import (
	"context"
	"encoding/json"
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
	conn, _, e := websocket.Dial(cctx, u.String(), nil)
	if e != nil {
		out["status"] = "unavailable"
		out["message"] = "Не удалось подключиться к Gemini Live."
		return out
	}
	defer conn.CloseNow()
	b, _ := json.Marshal(g.setupPayload())
	if e = conn.Write(cctx, websocket.MessageText, b); e != nil {
		out["status"] = "unavailable"
		out["message"] = "Не удалось отправить запрос Gemini Live."
		return out
	}
	for {
		typ, msg, e := conn.Read(cctx)
		if e != nil {
			s := strings.ToLower(e.Error())
			switch {
			case strings.Contains(s, "quota") || strings.Contains(s, "exceeded") || strings.Contains(s, "resource_exhausted"):
				out["status"] = "quota_exceeded"
				out["message"] = "Квота Gemini Live исчерпана — проверь план и лимиты в Google AI Studio."
			case strings.Contains(s, "401") || strings.Contains(s, "403") || strings.Contains(s, "unauth") || strings.Contains(s, "api key"):
				out["status"] = "auth_failed"
				out["message"] = "Ключ Gemini отклонён."
			case cctx.Err() != nil:
				out["status"] = "timeout"
				out["message"] = "Gemini Live не ответил вовремя."
			default:
				out["status"] = "error"
				out["message"] = "Ошибка подключения Gemini Live."
			}
			return out
		}
		if typ != websocket.MessageText && typ != websocket.MessageBinary {
			continue
		}
		var ev struct {
			SetupComplete json.RawMessage `json:"setupComplete"`
			Error         *struct {
				Code    int    `json:"code"`
				Status  string `json:"status"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(msg, &ev) != nil {
			continue
		}
		if ev.Error != nil {
			s := strings.ToLower(ev.Error.Status + " " + ev.Error.Message)
			if ev.Error.Code == 401 || ev.Error.Code == 403 || strings.Contains(s, "api key") {
				out["status"] = "auth_failed"
				out["message"] = "Ключ Gemini отклонён."
			} else if strings.Contains(s, "quota") || strings.Contains(s, "exceeded") || strings.Contains(s, "resource") {
				out["status"] = "quota_exceeded"
				out["message"] = "Квота Gemini Live исчерпана."
			} else {
				out["status"] = "error"
				out["message"] = "Gemini Live вернул ошибку."
			}
			return out
		}
		if len(ev.SetupComplete) > 0 {
			out["status"] = "ok"
			out["message"] = "Gemini Live доступен, квота не исчерпана."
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
	default:
		out["status"] = "bridge_ready"
		out["message"] = "Мост готов; остаток квоты Voice проверяется при реальном запросе."
	}
	return out
}

func registerVoiceQuota(s *core, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/voice/models", s.protected(func(w http.ResponseWriter, r *http.Request) {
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
		respond(w, 200, map[string]any{
			"gemini":        probeGeminiLive(r.Context()),
			"chatgpt_voice": probeVoiceBridge(r.Context()),
			"checked_at":    time.Now().UTC(),
		})
	}))
}
