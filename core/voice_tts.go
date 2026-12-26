package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

// Speech synthesis and Jarvis-style announcements. Jarvis is a separate layer:
// it never picks the dialogue assistant (Gemini Live / ChatGPT). A TTS provider
// is enabled only explicitly via YAGPT_TTS_ENGINE=gemini_live|realtime_api; for
// TTS the Gemini voice is created fresh, not the active dialogue engine.

var (
	errTTSInvalid = errors.New("invalid text for speech synthesis")
)

type voiceSynthesizer interface {
	Ready(context.Context) bool
	Synthesize(ctx context.Context, text string) ([]byte, error)
}

func ttsTextOK(s string) bool {
	return utf8.ValidString(s) && s != "" && utf8.RuneCountInString(s) <= 600 && strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) < 0
}

func announceTextOK(s string) bool {
	return utf8.ValidString(s) && s != "" && utf8.RuneCountInString(s) <= 300 && strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) < 0
}

func (s *core) ttsHandler(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text string `json:"text"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(&struct{}{}) != io.EOF {
		fail(w, 400, "invalid_tts_payload", "Expected {\"text\": \"...\"}")
		return
	}
	text := strings.TrimSpace(in.Text)
	if !ttsTextOK(text) {
		fail(w, 400, "invalid_tts_text", "Text must be 1–600 characters without control characters")
		return
	}
	syn := jarvisTTSProvider()
	if syn == nil {
		fail(w, 503, "tts_unavailable", "Jarvis TTS is disabled; set YAGPT_TTS_ENGINE=gemini_live or realtime_api")
		return
	}
	s.work(w, r, func(ctx context.Context) {
		start := time.Now()
		wav, e := syn.Synthesize(ctx, text)
		if e != nil {
			if errors.Is(e, errTTSInvalid) {
				fail(w, 400, "invalid_tts_text", "Text is not suitable for synthesis")
				return
			}
			if errors.Is(e, errGeminiNotConfigured) || errors.Is(e, errRealtimeNotConfigured) {
				fail(w, 503, "tts_unavailable", "Voice engine is not configured")
				return
			}
			if ctx.Err() != nil {
				fail(w, 408, "tts_cancelled", "Synthesis cancelled")
				return
			}
			logWarnf("tts: synthesis failed")
			fail(w, 502, "tts_failed", "Speech synthesis failed")
			return
		}
		if len(wav) < 44+1600 || len(wav) > maxReply || validWav(wav, false) != nil {
			fail(w, 502, "tts_failed", "Invalid synthesized audio")
			return
		}
		logInfof("tts: ok bytes=%d ms=%d", len(wav), time.Since(start).Milliseconds())
		w.Header().Set("Content-Type", "audio/wav")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(wav)
	})
}

// Keep volume and text in one job: audio focus can reorder independent jobs.
func (s *core) announceHandler(h http.Handler, w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text   string `json:"text"`
		Volume *int   `json:"volume"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(&struct{}{}) != io.EOF {
		fail(w, 400, "invalid_announce_payload", "Expected {\"text\": \"...\", \"volume\": 0–100}")
		return
	}
	text := strings.TrimSpace(in.Text)
	if !announceTextOK(text) {
		fail(w, 400, "invalid_announce_text", "Text must be 1–300 characters without control characters")
		return
	}
	if in.Volume != nil && (*in.Volume < 0 || *in.Volume > 100) {
		fail(w, 400, "invalid_announce_volume", "Volume must be 0–100")
		return
	}
	if syn := jarvisTTSProvider(); syn == nil || !syn.Ready(r.Context()) {
		fail(w, 503, "tts_unavailable", "Jarvis TTS is disabled or not configured")
		return
	}
	if in.Volume != nil && s.device.legacySayVolume() {
		rejectLegacyVolume(w)
		return
	}
	job := map[string]any{"operation": "say", "text": text}
	if in.Volume != nil {
		job["value"] = *in.Volume
	}
	if !queueVoiceJob(r.Context(), s, h, job) {
		fail(w, 503, "station_unavailable", "Station did not accept the announcement")
		return
	}
	logInfof("announce: queued text_len=%d volume_override=%t", utf8.RuneCountInString(text), in.Volume != nil)
	respond(w, 200, map[string]any{"ok": true, "status": "queued", "tts": true})
}

// ttsStatus checks local configuration only. A successful check is not a
// quota probe and must never synthesize speech or start a provider session.
func ttsStatus(ctx context.Context) map[string]any {
	syn := jarvisTTSProvider()
	engine := "off"
	switch syn.(type) {
	case *geminiVoice:
		engine = "gemini_live"
	case *realtimeVoice:
		engine = "realtime_api"
	}
	return map[string]any{"engine": engine, "configured": syn != nil && syn.Ready(ctx)}
}

// ttsReady reports whether the separate Jarvis TTS provider is enabled.
func (s *core) ttsReady() bool { return jarvisTTSProvider() != nil }

// jarvisTTSProvider is a test seam for the explicit Jarvis TTS setting.
var jarvisTTSProvider = func() voiceSynthesizer { return jarvisSynthesizer() }

// jarvisSynthesizer returns the TTS provider selected explicitly for Jarvis,
// independent of the dialogue assistant (Gemini/ChatGPT) choice.
func jarvisSynthesizer() voiceSynthesizer {
	switch strings.TrimSpace(strings.ToLower(os.Getenv("YAGPT_TTS_ENGINE"))) {
	case "gemini_live", "gemini":
		return newGeminiVoice()
	case "realtime_api", "realtime":
		return newRealtimeVoice()
	default:
		return nil
	}
}
