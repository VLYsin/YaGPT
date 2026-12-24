package main

import (
	"encoding/json"
	"io"
	"net/http"
)

// Offline only. Neither calling this handler nor selecting a profile opens a session.
func (s *core) registerRealtimeVoice(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/voice/integrations", s.protected(func(w http.ResponseWriter, r *http.Request) {
		preferred := voiceModeName(s.voice)
		if preferred == "unavailable" {
			preferred = "chatgpt_voice_app"
		}
		respond(w, 200, map[string]any{"staged_only": false, "station_switched": false, "preferred": preferred, "active": voiceModeName(s.voice), "local_speech": false, "profiles": []map[string]any{
			{"id": "chatgpt_voice_app", "surface": "official_chatgpt_app_or_web", "station_audio_bridge": true},
			{"id": "realtime_api", "surface": "official_openai_platform_api", "billing": "separate_api_billing", "station_audio_bridge": false, "server_side": true},
		}})
	}))
	mux.HandleFunc("GET /v1/voice/bridge/status", s.protected(func(w http.ResponseWriter, r *http.Request) {
		if g, ok := activeVoiceEngine(s.voice).(*geminiVoice); ok {
			respond(w, 200, geminiStatus(g, s.voice, r.Context()))
			return
		}
		if rt, ok := activeVoiceEngine(s.voice).(*realtimeVoice); ok {
			respond(w, 200, map[string]any{
				"mode": "realtime_api", "enabled": true, "ready": rt.Ready(r.Context()),
				"model": rt.model, "endpoint": rt.endpoint, "schema": rt.schema, "audio_turn": true, "local_speech": false,
				"instructions": []string{
					"Положить API-ключ в state/secrets/realtime-api-key (0600)",
					"При необходимости задать YAGPT_REALTIME_MODEL, YAGPT_REALTIME_VOICE, YAGPT_REALTIME_SCHEMA=ga|legacy",
					"Перезапустить Core; станция работает напрямую с сервером без ПК и браузера",
				},
			})
			return
		}
		b, _ := activeVoiceEngine(s.voice).(*voiceBridge)
		input, output, enabled := "", "", false
		if b != nil {
			input, output, enabled = b.inputSink, b.outputSink, b.enabled
		}
		data := map[string]any{
			"mode": "chatgpt_voice_app", "enabled": enabled, "ready": s.voiceReady(r.Context()),
			"input_sink": input, "output_sink": output, "audio_turn": true, "local_speech": false,
			"instructions": []string{
				"bash scripts/browser-voice-audio.py prepare",
				"sh scripts/browser-voice-open.sh https://chatgpt.com/ (микрофон YaGPT_Browser_Microphone, динамик YaGPT_Browser_Output)",
				"Включить в compose YAGPT_VOICE_BRIDGE=1 и перезапустить Core",
			},
		}
		if b != nil {
			for k, v := range b.browserStatus(r.Context()) {
				data[k] = v
			}
		}
		respond(w, 200, data)
	}))
	mux.HandleFunc("POST /v1/voice/bridge/probe", s.protected(s.voiceBridgeProbe))
	mux.HandleFunc("POST /v1/voice/realtime/preview", s.protected(realtimeVoicePreview))
}

func realtimeVoicePreview(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Profile string `json:"profile"`
		Voice   string `json:"voice"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(&struct{}{}) != io.EOF {
		fail(w, 400, "invalid_voice_preview", "Invalid preview payload")
		return
	}
	var next string
	switch p.Profile {
	case "chatgpt_voice_app":
		if p.Voice != "" {
			fail(w, 400, "invalid_voice_preview", "Choose the voice inside ChatGPT")
			return
		}
		next = "prepare_virtual_endpoints_and_open_official_voice_in_browser"
	case "realtime_api":
		if p.Voice == "" {
			p.Voice = "marin"
		}
		if p.Voice != "marin" && p.Voice != "cedar" {
			fail(w, 400, "invalid_voice_preview", "Unsupported preview voice")
			return
		}
		next = "requires_separate_api_billing_credentials_and_owner_approval"
	default:
		fail(w, 400, "invalid_voice_preview", "Unknown voice profile")
		return
	}
	respond(w, 200, map[string]any{"profile": p.Profile, "voice": p.Voice, "next_step": next, "preview_only": true, "network_requests": 0, "audio_capture": false, "applied": false})
}
