package main

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/coder/websocket"
)

// realtimeVoice uses the official OpenAI Realtime API directly from the Core
// server: station -> Core -> OpenAI. No PC, browser or local speech model.
type realtimeVoice struct {
	keyPath      string
	endpoint     string
	model        string
	voice        string
	schema       string // "ga" (default) or "legacy"
	instructions string
}

var (
	errRealtimeNotConfigured = errors.New("realtime api key is not configured")
	errRealtimeNoAudio       = errors.New("realtime api returned no audio")
)

func newVoiceEngine() voiceEngine {
	return newVoiceRouter()
}

func voiceModeName(v voiceEngine) string {
	if r, ok := v.(*voiceRouter); ok {
		return voiceModeName(r.pick(context.Background()))
	}
	switch v.(type) {
	case *geminiVoice:
		return "gemini_live"
	case *realtimeVoice:
		return "realtime_api"
	case *voiceBridge:
		return "chatgpt_voice_app"
	default:
		return "unavailable"
	}
}

func voiceFailure(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, errRealtimeNotConfigured), errors.Is(e, errGeminiNotConfigured):
		fail(w, 503, "voice_not_configured", "Configure a server voice API key or the browser bridge")
	case errors.Is(e, errRealtimeNoAudio), errors.Is(e, errVoiceBridgeNoSpeech):
		fail(w, 422, "no_speech", "No speech in the voice reply")
	case errors.Is(e, errVoiceBridgeUnavailable):
		fail(w, 503, "voice_bridge_unavailable", "Voice engine is not ready")
	case errors.Is(e, errVoiceBridgeTimeout):
		fail(w, 504, "voice_bridge_timeout", "Voice did not answer in time")
	default:
		fail(w, 502, "voice_failed", "Voice request failed")
	}
}

func newRealtimeVoice() *realtimeVoice {
	return &realtimeVoice{
		keyPath:      envOr("YAGPT_REALTIME_KEY_FILE", dataDir+"/secrets/realtime-api-key"),
		endpoint:     envOr("YAGPT_REALTIME_URL", "wss://api.openai.com/v1/realtime"),
		model:        envOr("YAGPT_REALTIME_MODEL", "gpt-realtime"),
		voice:        envOr("YAGPT_REALTIME_VOICE", "marin"),
		schema:       envOr("YAGPT_REALTIME_SCHEMA", "ga"),
		instructions: envOr("YAGPT_REALTIME_INSTRUCTIONS", "Ты голосовой ассистент. Отвечай кратко и естественно по-русски."),
	}
}

func (v *realtimeVoice) loadKey() (string, error) {
	b, e := readLocalState(v.keyPath, 4096, 0600)
	if e != nil {
		return "", e
	}
	key := strings.TrimSpace(string(b))
	if key == "" || len(key) > 512 || strings.ContainsAny(key, " \t\r\n") {
		return "", errors.New("invalid realtime api key file")
	}
	return key, nil
}

func (v *realtimeVoice) Ready(context.Context) bool {
	if v.endpoint == "" || v.model == "" {
		return false
	}
	_, e := v.loadKey()
	return e == nil
}

func (v *realtimeVoice) sessionPayload() map[string]any {
	if v.schema == "legacy" {
		return map[string]any{
			"type": "session.update",
			"session": map[string]any{
				"modalities":          []string{"text", "audio"},
				"instructions":        v.instructions,
				"voice":               v.voice,
				"input_audio_format":  "pcm16",
				"output_audio_format": "pcm16",
				"turn_detection":      nil,
			},
		}
	}
	return map[string]any{
		"type": "session.update",
		"session": map[string]any{
			"type":              "realtime",
			"output_modalities": []string{"audio"},
			"instructions":      v.instructions,
			"audio": map[string]any{
				"input": map[string]any{
					"format":         map[string]any{"type": "audio/pcm", "rate": 24000},
					"turn_detection": nil,
				},
				"output": map[string]any{
					"format": map[string]any{"type": "audio/pcm", "rate": 24000},
					"voice":  v.voice,
				},
			},
		},
	}
}

func (v *realtimeVoice) Exchange(ctx context.Context, wav []byte) ([]byte, error) {
	if validWav(wav, true) != nil {
		return nil, errWav
	}
	key, e := v.loadKey()
	if e != nil {
		if os.IsNotExist(e) {
			return nil, errRealtimeNotConfigured
		}
		return nil, errRealtimeNotConfigured
	}
	pcm, rate, e := wavPCM16(wav)
	if e != nil || rate != bridgeRate {
		return nil, errWav
	}
	// Realtime API expects PCM16 mono 24 kHz.
	input := resamplePCM16(pcm, rate, 24000)
	u, e := url.Parse(v.endpoint)
	if e != nil {
		return nil, errRealtimeNotConfigured
	}
	q := u.Query()
	q.Set("model", v.model)
	u.RawQuery = q.Encode()
	conn, response, e := websocket.Dial(ctx, u.String(), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + key}},
	})
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		logWarnf("realtime: dial failed: %s", voiceFailureLabel(e, response))
		return nil, fmt.Errorf("realtime dial failed")
	}
	logDebugf("realtime: ws connected model=%s schema=%s", v.model, v.schema)
	defer conn.CloseNow()
	conn.SetReadLimit(16 << 20)

	send := func(obj any) error {
		b, e := json.Marshal(obj)
		if e != nil {
			return e
		}
		return conn.Write(ctx, websocket.MessageText, b)
	}
	if e = send(v.sessionPayload()); e != nil {
		return nil, errRealtimeNotConfigured
	}
	const chunk = 32000
	for off := 0; off < len(input); off += chunk {
		end := off + chunk
		if end > len(input) {
			end = len(input)
		}
		if e = send(map[string]any{"type": "input_audio_buffer.append", "audio": base64.StdEncoding.EncodeToString(input[off:end])}); e != nil {
			return nil, errRealtimeNotConfigured
		}
	}
	if e = send(map[string]any{"type": "input_audio_buffer.commit"}); e != nil {
		return nil, errRealtimeNotConfigured
	}
	if e = send(map[string]any{"type": "response.create"}); e != nil {
		return nil, errRealtimeNotConfigured
	}

	var out []byte
	for {
		typ, msg, e := conn.Read(ctx)
		if e != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errors.New("realtime stream ended")
		}
		if typ != websocket.MessageText {
			continue
		}
		var ev struct {
			Type  string `json:"type"`
			Delta string `json:"delta"`
			Error *struct {
				Type    string `json:"type"`
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(msg, &ev) != nil {
			continue
		}
		switch ev.Type {
		case "response.audio.delta", "response.output_audio.delta":
			chunk, e := base64.StdEncoding.DecodeString(ev.Delta)
			if e != nil {
				return nil, errors.New("realtime invalid audio delta")
			}
			if len(out)+len(chunk) > maxReply {
				return nil, errors.New("realtime response too large")
			}
			out = append(out, chunk...)
		case "response.done":
			if len(out) == 0 {
				logWarnf("realtime: response without audio")
				return nil, errRealtimeNoAudio
			}
			logInfof("realtime: reply ok bytes=%d", len(out))
			reply := resamplePCM16(out, 24000, bridgeRate)
			return encodePCMWAV(reply, bridgeRate), nil
		case "error":
			if ev.Error != nil {
				logWarnf("realtime api error: code=%q type=%q", voiceProviderCode(ev.Error.Code), voiceProviderCode(ev.Error.Type))
				if ev.Error.Code == "invalid_api_key" {
					return nil, errRealtimeNotConfigured
				}
			}
			return nil, errors.New("realtime api error")
		}
	}
}

func wavPCM16(b []byte) ([]byte, int, error) {
	if validWav(b, false) != nil {
		return nil, 0, errWav
	}
	rate := 0
	i := 12
	for i+8 <= len(b) {
		kind := string(b[i : i+4])
		n := int(binary.LittleEndian.Uint32(b[i+4 : i+8]))
		start := i + 8
		if n < 0 || start+n > len(b) {
			return nil, 0, errWav
		}
		switch kind {
		case "fmt ":
			if n < 16 {
				return nil, 0, errWav
			}
			rate = int(binary.LittleEndian.Uint32(b[start+4 : start+8]))
		case "data":
			if rate == 0 {
				return nil, 0, errWav
			}
			return b[start : start+n], rate, nil
		}
		i = start + n + n%2
	}
	return nil, 0, errWav
}

// resamplePCM16 converts mono PCM16 between sample rates with linear interpolation.
func resamplePCM16(pcm []byte, from, to int) []byte {
	inN := len(pcm) / 2
	if from == to || inN == 0 || from <= 0 || to <= 0 {
		return append([]byte(nil), pcm[:inN*2]...)
	}
	outN := int(int64(inN) * int64(to) / int64(from))
	if outN < 1 {
		outN = 1
	}
	out := make([]byte, outN*2)
	for i := 0; i < outN; i++ {
		pos := float64(i) * float64(from) / float64(to)
		i0 := int(pos)
		frac := pos - float64(i0)
		if i0 >= inN {
			i0 = inN - 1
			frac = 0
		}
		i1 := i0 + 1
		if i1 >= inN {
			i1 = inN - 1
		}
		s0 := float64(int16(binary.LittleEndian.Uint16(pcm[i0*2:])))
		s1 := float64(int16(binary.LittleEndian.Uint16(pcm[i1*2:])))
		v := int16(s0 + (s1-s0)*frac)
		binary.LittleEndian.PutUint16(out[i*2:], uint16(v))
	}
	return out
}

// Synthesize speaks a short text verbatim with the active Realtime API voice.
func (v *realtimeVoice) Synthesize(ctx context.Context, text string) ([]byte, error) {
	if !ttsTextOK(strings.TrimSpace(text)) {
		return nil, errTTSInvalid
	}
	key, e := v.loadKey()
	if e != nil {
		return nil, errRealtimeNotConfigured
	}
	u, e := url.Parse(v.endpoint)
	if e != nil {
		return nil, errRealtimeNotConfigured
	}
	q := u.Query()
	q.Set("model", v.model)
	u.RawQuery = q.Encode()
	conn, _, e := websocket.Dial(ctx, u.String(), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + key}},
	})
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("realtime dial failed")
	}
	defer conn.CloseNow()
	conn.SetReadLimit(16 << 20)
	send := func(obj any) error {
		b, e := json.Marshal(obj)
		if e != nil {
			return e
		}
		return conn.Write(ctx, websocket.MessageText, b)
	}
	payload := v.sessionPayload()
	if sess, ok := payload["session"].(map[string]any); ok {
		sess["instructions"] = "Ты озвучиваешь тексты объявлений. Произнеси текст пользователя дословно на языке оригинала, без пояснений и без своих добавлений."
		if v.schema == "legacy" {
			sess["modalities"] = []string{"audio"}
		} else {
			sess["output_modalities"] = []string{"audio"}
		}
	}
	if e = send(payload); e != nil {
		return nil, errRealtimeNotConfigured
	}
	if e = send(map[string]any{
		"type": "conversation.item.create",
		"item": map[string]any{
			"type":    "message",
			"role":    "user",
			"content": []map[string]any{{"type": "input_text", "text": text}},
		},
	}); e != nil {
		return nil, errors.New("realtime item failed")
	}
	if e = send(map[string]any{"type": "response.create"}); e != nil {
		return nil, errors.New("realtime response failed")
	}
	var out []byte
	for {
		typ, msg, e := conn.Read(ctx)
		if e != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errors.New("realtime tts stream ended")
		}
		if typ != websocket.MessageText {
			continue
		}
		var ev struct {
			Type  string `json:"type"`
			Delta string `json:"delta"`
			Error *struct {
				Type    string `json:"type"`
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(msg, &ev) != nil {
			continue
		}
		switch ev.Type {
		case "response.audio.delta", "response.output_audio.delta":
			chunk, e := base64.StdEncoding.DecodeString(ev.Delta)
			if e != nil {
				return nil, errors.New("realtime invalid audio delta")
			}
			if len(out)+len(chunk) > maxReply {
				return nil, errors.New("realtime response too large")
			}
			out = append(out, chunk...)
		case "response.done":
			if len(out) == 0 {
				return nil, errRealtimeNoAudio
			}
			reply := resamplePCM16(out, 24000, bridgeRate)
			return encodePCMWAV(reply, bridgeRate), nil
		case "error":
			if ev.Error != nil {
				logWarnf("realtime tts error: code=%q type=%q", voiceProviderCode(ev.Error.Code), voiceProviderCode(ev.Error.Type))
				if ev.Error.Code == "invalid_api_key" {
					return nil, errRealtimeNotConfigured
				}
			}
			return nil, errors.New("realtime tts api error")
		}
	}
}
