package main

import (
	"context"
	"os"
	"strings"
)

// voiceRouter picks the speech backend per call: explicit env override,
// otherwise Gemini Live if its key exists, then OpenAI Realtime, then the
// subscription browser bridge.
type voiceRouter struct{ bridge *voiceBridge }

func newVoiceRouter() *voiceRouter { return &voiceRouter{bridge: newVoiceBridge()} }

func (r *voiceRouter) pick(ctx context.Context) voiceEngine {
	mode := strings.TrimSpace(os.Getenv("YAGPT_VOICE_ENGINE"))
	g := newGeminiVoice()
	rt := newRealtimeVoice()
	switch mode {
	case "gemini_live":
		return g
	case "realtime_api":
		return rt
	case "chatgpt_voice_app":
		return r.bridge
	case "", "auto":
		if g.Ready(ctx) {
			return g
		}
		if rt.Ready(ctx) {
			return rt
		}
		return r.bridge
	default:
		return r.bridge
	}
}

func (r *voiceRouter) Exchange(ctx context.Context, wav []byte) ([]byte, error) {
	return r.pick(ctx).Exchange(ctx, wav)
}

func (r *voiceRouter) ExchangeWithTools(ctx context.Context, wav []byte, tool voiceToolFunc) ([]byte, error) {
	e := r.pick(ctx)
	if g, ok := e.(*geminiVoice); ok {
		return g.ExchangeWithTools(ctx, wav, tool)
	}
	return e.Exchange(ctx, wav)
}

// ExchangeWithEngine selects an explicit wake-word entity. "gpt" uses the
// official ChatGPT browser voice bridge; "gemini" uses Gemini Live directly.
func (r *voiceRouter) ExchangeWithEngine(ctx context.Context, wav []byte, tool voiceToolFunc, engine string) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case "gemini":
		g := newGeminiVoice()
		if !g.Ready(ctx) {
			return nil, errGeminiNotConfigured
		}
		return g.ExchangeWithTools(ctx, wav, tool)
	case "gpt", "chatgpt":
		if r.bridge == nil {
			return nil, errVoiceBridgeUnavailable
		}
		return r.bridge.Exchange(ctx, wav)
	default:
		return r.ExchangeWithTools(ctx, wav, tool)
	}
}

func (r *voiceRouter) Ready(ctx context.Context) bool {
	return r.pick(ctx).Ready(ctx)
}

func activeVoiceEngine(v voiceEngine) voiceEngine {
	if r, ok := v.(*voiceRouter); ok {
		return r.pick(context.Background())
	}
	return v
}
