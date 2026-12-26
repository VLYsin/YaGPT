package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"time"
)

// Preserve the device protocol's historical browser label; implicit turns
// can also use the configured Gemini or Realtime route.
func deviceVoiceProvider(v voiceEngine, engine string) string {
	switch engine {
	case "gemini":
		return "gemini_live"
	case "gpt", "chatgpt":
		return "chatgpt_voice"
	}
	switch mode := voiceModeName(v); mode {
	case "gemini_live", "realtime_api":
		return mode
	}
	return "chatgpt_voice"
}

func deviceCapabilities(c deviceConfig, voice voiceEngine) map[string]any {
	return map[string]any{"protocol": 1, "turn": true, "turn_path": "/device/v1/turn", "provider": deviceVoiceProvider(voice, ""), "model": "", "timezone": c.Timezone, "input": map[string]any{"format": "wav", "sample_rate": 16000, "channels": 1, "max_bytes": maxAudio, "max_seconds": 20}, "output": map[string]any{"format": "wav", "sample_rate": 16000, "channels": 1}}
}

// Trusted in-process calls only. Paths and bodies are created by this package;
// never dispatch a URL, method or credentials supplied by the device or a model.
func turnLocal(ctx context.Context, s *core, h http.Handler, method, path string, body []byte, out any) int {
	req, e := http.NewRequestWithContext(ctx, method, path, bytes.NewReader(body))
	if e != nil {
		return 500
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code >= 200 && w.Code < 300 && out != nil && (w.Body.Len() > 64<<10 || json.Unmarshal(w.Body.Bytes(), out) != nil) {
		return 502
	}
	return w.Code
}

// turn sends a single WAV to the selected voice engine. Tool actions require
// execute=true, independently of the chosen assistant.
func (d *deviceGateway) turn(s *core, h http.Handler, c deviceConfig, w http.ResponseWriter, r *http.Request) {
	var id [16]byte
	if _, e := rand.Read(id[:]); e != nil {
		fail(w, 503, "unavailable", "Cannot allocate request ID")
		return
	}
	w.Header().Set("X-Request-ID", hex.EncodeToString(id[:]))
	q, e := url.ParseQuery(r.URL.RawQuery)
	if e != nil {
		fail(w, 400, "invalid_turn_options", "Invalid turn options")
		return
	}
	for k, vals := range q {
		if len(vals) != 1 {
			fail(w, 400, "invalid_turn_options", "Repeated turn option")
			return
		}
		switch k {
		case "execute":
			if vals[0] != "true" && vals[0] != "false" {
				fail(w, 400, "invalid_turn_options", "Invalid execute")
				return
			}
		case "session_id":
			if !mediaIDOK(vals[0]) {
				fail(w, 400, "invalid_session", "Invalid session ID")
				return
			}
		case "engine":
			if vals[0] != "gemini" && vals[0] != "gpt" && vals[0] != "chatgpt" {
				fail(w, 400, "invalid_engine", "Invalid wake engine")
				return
			}
		default:
			fail(w, 400, "invalid_turn_options", "Unknown turn option")
			return
		}
	}
	engine := q.Get("engine")
	eventProvider := deviceVoiceProvider(s.voice, engine)
	s.work(w, r, func(ctx context.Context) {
		start := time.Now()
		outcome := "error"
		defer func() {
			if ctx.Err() != nil {
				outcome = eventResult(ctx, ctx.Err())
			}
			logInfof("turn: request=%x engine=%q outcome=%s provider=%s ms=%d", id[:6], q.Get("engine"), outcome, eventProvider, time.Since(start).Milliseconds())
			s.events.record("turn", outcome, time.Since(start), c.ID, eventProvider, "")
		}()
		d.turnCount.Add(1)
		defer func() { d.turnLastMS.Store(uint64(time.Since(start).Milliseconds())) }()
		active := func() bool {
			if ctx.Err() != nil {
				fail(w, 408, "turn_cancelled", "Turn cancelled or timed out")
				return false
			}
			return true
		}
		if !active() {
			return
		}
		audio, e := readSized(r.Body, r.ContentLength, maxAudio)
		if e != nil || validWav(audio, true) != nil {
			fail(w, 400, "invalid_audio", "Expected mono PCM16 16 kHz WAV, up to 20 seconds")
			return
		}
		reply, e := s.exchangeVoiceEngine(ctx, audio, h, engine, q.Get("execute") == "true")
		if !active() {
			return
		}
		if e != nil {
			voiceFailure(w, e)
			return
		}
		if len(reply) > maxReply || validWav(reply, false) != nil {
			fail(w, 502, "voice_bridge_failed", "Invalid voice bridge reply")
			return
		}
		w.Header().Set("X-YaGPT-Provider", eventProvider)
		w.Header().Set("X-YaGPT-Intent", "chat")
		w.Header().Set("Content-Type", "audio/wav")
		w.Header().Set("Content-Length", strconv.Itoa(len(reply)))
		w.Header().Set("X-YaGPT-Duration-Ms", strconv.FormatInt(time.Since(start).Milliseconds(), 10))
		if _, e = w.Write(reply); e == nil {
			d.turnOK.Add(1)
			outcome = "ok"
		}
	})
}

func deviceWeatherSpeech(ctx context.Context, s *core, h http.Handler, day int) string {
	var weather weatherResult
	switch turnLocal(ctx, s, h, "GET", "/v1/weather", nil, &weather) {
	case 200:
		return weatherSpeech(weather, day, time.Now())
	case 409:
		return "Проверьте местоположение в настройках и повторите запрос прогноза."
	default:
		return "Сейчас не удалось получить данные о погоде."
	}
}

func spokenClock(h, m int) string {
	quantity := func(n int, one, few, many string) string {
		word := many
		if n%100 < 11 || n%100 > 14 {
			switch n % 10 {
			case 1:
				word = one
			case 2, 3, 4:
				word = few
			}
		}
		return strconv.Itoa(n) + " " + word
	}
	if m == 0 {
		if h == 0 {
			return "Сейчас полночь."
		}
		if h == 12 {
			return "Сейчас полдень."
		}
		return "Сейчас ровно " + quantity(h, "час", "часа", "часов") + "."
	}
	return "Сейчас " + quantity(h, "час", "часа", "часов") + " " + quantity(m, "минута", "минуты", "минут") + "."
}
