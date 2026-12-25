package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

var wakeASRURL = envOr("YAGPT_WAKE_ASR_URL", "http://wake-asr:18782/recognize")

// wakeRecognizeTarget chooses the local wake recognizer according to the saved
// component settings: server Vosk/Whisper by default, or the local TFLite model.
func wakeRecognizeTarget() string {
	store := &componentStore{path: filepath.Join(dataDir, "components.json")}
	if cfg, err := store.load(); err == nil && cfg.Wake.Engine == "local_tflite" {
		return envOr("YAGPT_WAKE_TFLITE_URL", "http://172.17.0.1:18783/recognize")
	}
	return wakeASRURL
}

// speechCheck returns the Whisper transcript for a short follow-up utterance so
// the station can ignore background music/noise before sending it to Gemini.
func (d *deviceGateway) speechCheck(w http.ResponseWriter, r *http.Request) {
	audio, e := readSized(r.Body, r.ContentLength, 400<<10)
	if e != nil || validWav(audio, true) != nil {
		fail(w, 400, "invalid_audio", "Expected mono PCM16 16 kHz WAV")
		return
	}
	target := strings.Replace(wakeASRURL, "/recognize", "/transcribe", 1)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "POST", target, bytes.NewReader(audio))
	if e != nil {
		fail(w, 503, "wake_asr_unavailable", "Speech recognizer unavailable")
		return
	}
	req.Header.Set("Content-Type", "audio/wav")
	resp, e := http.DefaultClient.Do(req)
	if e != nil {
		fail(w, 503, "wake_asr_unavailable", "Speech recognizer unavailable")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		fail(w, 502, "wake_asr_failed", "Speech recognizer failed")
		return
	}
	b, e := readLimited(resp.Body, 4096)
	if e != nil {
		fail(w, 502, "wake_asr_failed", "Speech recognizer failed")
		return
	}
	var out struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(b, &out) != nil {
		fail(w, 502, "wake_asr_failed", "Speech recognizer failed")
		return
	}
	text := strings.TrimSpace(out.Text)
	if len(text) > 300 {
		text = text[:300]
	}
	respond(w, 200, map[string]any{"text": text})
}

func wakeKindForText(text string) string {
	parts := strings.Fields(strings.ToLower(strings.TrimSpace(text)))
	if len(parts) == 0 || len(parts) > 9 {
		return ""
	}
	// wake-asr returns "cancel" for a plain "стоп"/"отмена" (dialog stop, not an alarm).
	if len(parts) == 1 && parts[0] == "cancel" {
		return "cancel"
	}
	// Only a clean wake phrase counts: repeated identical words are tolerated,
	// but mixed grammar output (e.g. "pause stop gemini resume") is rejected to
	// avoid replying to background speech.
	allIn := func(allowed ...string) bool {
		for _, p := range parts {
			ok := false
			for _, a := range allowed {
				if p == a {
					ok = true
					break
				}
			}
			if !ok {
				return false
			}
		}
		return true
	}
	// Wake word at the very start of the utterance is valid even if Vosk
	// emits trailing grammar fragments for the rest of the question.
	if parts[0] == "джемини" || parts[0] == "джимини" || parts[0] == "жимини" || parts[0] == "жемини" || parts[0] == "гемини" || parts[0] == "gemini" {
		return "gemini"
	}
	if parts[0] == "джи" && len(parts) >= 2 && parts[1] == "пи" || parts[0] == "джипити" || parts[0] == "gpt" {
		return "gpt"
	}
	if allIn("джемини", "джимини", "жимини", "жемини", "гемини", "gemini") {
		return "gemini"
	}
	if allIn("джи", "пи", "ти") && len(parts)%3 == 0 {
		ok := true
		for i := 0; i < len(parts); i += 3 {
			if parts[i] != "джи" || parts[i+1] != "пи" || parts[i+2] != "ти" {
				ok = false
				break
			}
		}
		if ok {
			return "gpt"
		}
	}
	if allIn("джипити", "gpt") || strings.Join(parts, " ") == "джи пи" {
		return "gpt"
	}
	if allIn("стоп", "отмена", "stop", "cancel") {
		return "stop"
	}
	if allIn("пауза", "pause") {
		return "snooze"
	}
	if allIn("продолжи", "продолжить", "continue", "resume") {
		return "resume"
	}
	return ""
}

// wakeCheck relays one short VAD-trimmed utterance from the station to the
// local Vosk keyword recognizer. Audio stays on the home server.
func (d *deviceGateway) wakeCheck(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	audio, e := readSized(r.Body, r.ContentLength, 400<<10)
	if e != nil || validWav(audio, true) != nil {
		fail(w, 400, "invalid_audio", "Expected mono PCM16 16 kHz WAV")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "POST", wakeRecognizeTarget(), bytes.NewReader(audio))
	if e != nil {
		fail(w, 503, "wake_asr_unavailable", "Wake recognizer unavailable")
		return
	}
	req.Header.Set("Content-Type", "audio/wav")
	resp, e := http.DefaultClient.Do(req)
	if e != nil {
		logWarnf("wake-check: wake asr unreachable: %s", sanitizeVoiceText(e.Error()))
		fail(w, 503, "wake_asr_unavailable", "Wake recognizer unavailable")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		logWarnf("wake-check: wake asr status=%d", resp.StatusCode)
		fail(w, 502, "wake_asr_failed", "Wake recognizer failed")
		return
	}
	b, e := readLimited(resp.Body, 4096)
	if e != nil {
		fail(w, 502, "wake_asr_failed", "Wake recognizer failed")
		return
	}
	var out struct {
		Text  string  `json:"text"`
		Kind  string  `json:"kind"`
		Score float64 `json:"score"`
	}
	if json.Unmarshal(b, &out) != nil {
		fail(w, 502, "wake_asr_failed", "Wake recognizer failed")
		return
	}
	text := strings.TrimSpace(out.Text)
	if len(text) > 200 {
		text = text[:200]
	}
	kind := wakeKindForText(text)
	if kind == "" {
		switch strings.TrimSpace(out.Kind) {
		case "gemini", "gpt", "stop", "snooze", "resume", "cancel":
			kind = strings.TrimSpace(out.Kind)
		}
	}
	if kind != "" {
		logInfof("wake-check: kind=%s ms=%d text=%q", kind, time.Since(start).Milliseconds(), sanitizeVoiceText(text))
	} else {
		logDebugf("wake-check: no match text_len=%d ms=%d", len(text), time.Since(start).Milliseconds())
	}
	respond(w, 200, map[string]any{"text": text, "kind": kind})
}
