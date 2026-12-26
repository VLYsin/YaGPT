package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

var wakeASRURL = envOr("YAGPT_WAKE_ASR_URL", "http://wake-asr:18782/recognize")

// Do not send microphone fragments to an environment proxy or follow redirects.
var wakeHTTP = &http.Client{
	Transport:     &http.Transport{MaxIdleConns: 4, IdleConnTimeout: 45 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func loadWakeConfig() (wakeComponent, error) {
	store := &componentStore{path: filepath.Join(dataDir, "components.json")}
	cfg, err := store.load()
	return cfg.Wake, err
}

func (cfg wakeComponent) target() string {
	if cfg.Engine == "local_tflite" {
		return envOr("YAGPT_WAKE_TFLITE_URL", "http://172.17.0.1:18783/recognize")
	}
	return wakeASRURL
}

func wakeRecognizeTarget() string {
	cfg, err := loadWakeConfig()
	if err != nil {
		return ""
	}
	return cfg.target()
}

func wakeEndpoint(target, endpoint string) string {
	u, err := url.Parse(target)
	if err != nil || !strings.HasSuffix(u.Path, "/recognize") {
		return ""
	}
	u.Path = strings.TrimSuffix(u.Path, "/recognize") + endpoint
	return u.String()
}

// speechCheck returns the Whisper transcript for a short follow-up utterance so
// the station can ignore background music/noise before sending it to Gemini.
func (d *deviceGateway) speechCheck(w http.ResponseWriter, r *http.Request) {
	audio, e := readSized(r.Body, r.ContentLength, 400<<10)
	if e != nil || validWav(audio, true) != nil {
		fail(w, 400, "invalid_audio", "Expected mono PCM16 16 kHz WAV")
		return
	}
	target := wakeEndpoint(wakeASRURL, "/transcribe")
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "POST", target, bytes.NewReader(audio))
	if e != nil {
		fail(w, 503, "wake_asr_unavailable", "Speech recognizer unavailable")
		return
	}
	req.Header.Set("Content-Type", "audio/wav")
	resp, e := wakeHTTP.Do(req)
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
	text := truncateRunes(strings.TrimSpace(out.Text), 300)
	respond(w, 200, map[string]any{"text": text})
}

func wakeKindForText(text string) string {
	parts := strings.Fields(strings.ToLower(strings.TrimSpace(text)))
	if len(parts) == 0 || len(parts) > 9 {
		return ""
	}
	// A dialog cancellation is distinct from a stop command during a ring.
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
// configured keyword recognizer. Audio stays on the home server.
func (d *deviceGateway) wakeCheck(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	params, err := url.ParseQuery(r.URL.RawQuery)
	mode := params.Get("mode")
	if values, present := params["mode"]; err != nil || present && (len(values) != 1 || mode != "idle" && mode != "ring") {
		fail(w, 400, "invalid_wake_mode", "Expected idle or ring")
		return
	}
	audio, e := readSized(r.Body, r.ContentLength, 400<<10)
	if e != nil || validWav(audio, true) != nil {
		fail(w, 400, "invalid_audio", "Expected mono PCM16 16 kHz WAV")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	cfg, e := loadWakeConfig()
	if e != nil {
		logWarnf("wake-check: invalid component settings")
		fail(w, 503, "wake_settings_unavailable", "Wake settings unavailable")
		return
	}
	req, e := http.NewRequestWithContext(ctx, "POST", cfg.target(), bytes.NewReader(audio))
	if e != nil {
		fail(w, 503, "wake_asr_unavailable", "Wake recognizer unavailable")
		return
	}
	req.Header.Set("Content-Type", "audio/wav")
	if mode != "" && cfg.Engine == "local_tflite" {
		req.Header.Set("X-YaGPT-Wake-Mode", mode)
	}
	resp, e := wakeHTTP.Do(req)
	if e != nil {
		logWarnf("wake-check: engine=%s unreachable ms=%d", cfg.Engine, time.Since(start).Milliseconds())
		fail(w, 503, "wake_asr_unavailable", "Wake recognizer unavailable")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		logWarnf("wake-check: engine=%s status=%d", cfg.Engine, resp.StatusCode)
		fail(w, 502, "wake_asr_failed", "Wake recognizer failed")
		return
	}
	b, e := readLimited(resp.Body, 4096)
	if e != nil {
		fail(w, 502, "wake_asr_failed", "Wake recognizer failed")
		return
	}
	var out struct {
		Text      string   `json:"text"`
		Kind      string   `json:"kind"`
		Score     *float64 `json:"score"`
		Class     *int     `json:"class"`
		Threshold float64  `json:"threshold"`
		NameMS    *int     `json:"name_ms"`
		TailMS    *int     `json:"tail_ms"`
	}
	if json.Unmarshal(b, &out) != nil || out.Score != nil && (*out.Score < 0 || *out.Score > 1) || out.Threshold < 0 || out.Threshold > 1 {
		fail(w, 502, "wake_asr_failed", "Invalid recognizer response")
		return
	}
	text := truncateRunes(strings.TrimSpace(out.Text), 200)
	kind := wakeKindForText(text)
	if kind == "" {
		kind = validWakeKind(out.Kind)
	}
	result := map[string]any{}
	if cfg.Engine == "local_tflite" {
		// A missing score must not bypass the administrator's lower bound.
		if out.Score == nil {
			fail(w, 502, "wake_asr_failed", "Missing TFLite score")
			return
		}
		// The classifier, not free-form text, authorizes activation.
		kind = validWakeKind(out.Kind)
		text = ""
		cutoff := out.Threshold
		if kind == "gemini" || kind == "gpt" {
			cutoff = max(cutoff, cfg.Threshold)
			if out.NameMS != nil || out.TailMS != nil {
				if out.NameMS == nil || out.TailMS == nil || *out.NameMS < 0 || *out.TailMS < 0 || *out.TailMS > 20000 {
					fail(w, 502, "wake_asr_failed", "Invalid wake timing")
					return
				}
				// A late match inside an unrelated conversation is not a call.
				if *out.NameMS > 1200 {
					kind = ""
				}
				result["has_question"] = kind != "" && *out.TailMS >= 200
				logDebugf("wake-check: name_ms=%d tail_ms=%d", *out.NameMS, *out.TailMS)
			}
		}
		if *out.Score < cutoff {
			kind = ""
		}
		if kind == "" {
			delete(result, "has_question")
		}
		class := -1
		if out.Class != nil {
			class = *out.Class
		}
		result["score"], result["threshold"], result["class"] = *out.Score, cutoff, class
		logDebugf("wake-check: engine=local_tflite class=%d score=%.4f threshold=%.4f", class, *out.Score, cutoff)
	}
	// Old helpers may not implement ring mode. An alarm must never start a voice turn.
	if mode == "ring" && kind != "stop" && kind != "snooze" {
		kind, text = "", ""
		delete(result, "has_question")
	}
	if kind != "" {
		logInfof("wake-check: kind=%s engine=%s ms=%d", kind, cfg.Engine, time.Since(start).Milliseconds())
	} else {
		logDebugf("wake-check: no match engine=%s ms=%d", cfg.Engine, time.Since(start).Milliseconds())
	}
	result["text"], result["kind"] = text, kind
	respond(w, 200, result)
}

func validWakeKind(kind string) string {
	switch v := strings.TrimSpace(kind); v {
	case "gemini", "gpt", "stop", "snooze", "resume", "cancel":
		return v
	}
	return ""
}

// Probe only the configured service; clients cannot supply a URL or audio here.
// Never relay recognizer error bodies, request details or paths to the browser.
func wakeStatus(w http.ResponseWriter, r *http.Request) {
	cfg, err := loadWakeConfig()
	if err != nil {
		fail(w, 503, "wake_settings_unavailable", "Wake settings unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", wakeEndpoint(cfg.target(), "/healthz"), nil)
	if err != nil {
		fail(w, 503, "wake_asr_unavailable", "Wake recognizer unavailable")
		return
	}
	resp, err := wakeHTTP.Do(req)
	if err != nil {
		fail(w, 503, "wake_asr_unavailable", "Wake recognizer unavailable")
		return
	}
	defer resp.Body.Close()
	var health struct {
		Status     string         `json:"status"`
		Mode       string         `json:"mode"`
		Model      string         `json:"model"`
		Mapping    map[int]string `json:"mapping"`
		Thresholds []float64      `json:"thresholds"`
	}
	body, err := readLimited(resp.Body, 8192)
	if err != nil || resp.StatusCode != 200 || json.Unmarshal(body, &health) != nil || health.Status != "ok" {
		fail(w, 502, "wake_asr_failed", "Invalid recognizer health response")
		return
	}
	tflite := health.Mode == "station" || health.Mode == "micro"
	if tflite != (cfg.Engine == "local_tflite") {
		fail(w, 502, "wake_engine_mismatch", "Recognizer does not match the saved engine")
		return
	}
	result := map[string]any{"ready": true, "mode": "vosk"}
	if tflite {
		result["mode"] = health.Mode
		if health.Model != "" {
			result["model"] = filepath.Base(health.Model)
		}
		thresholds := map[string]float64{}
		for i, k := range health.Mapping {
			kind := validWakeKind(k)
			if kind != "" && i >= 0 && i < len(health.Thresholds) && health.Thresholds[i] > 0 && health.Thresholds[i] <= 1 {
				thresholds[kind] = health.Thresholds[i]
			}
		}
		result["thresholds"] = thresholds
	}
	respond(w, 200, result)
}
