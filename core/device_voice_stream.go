package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// turnStream keeps the event-stream contract for station clients while the
// whole answer is produced by the official ChatGPT Voice audio bridge.
func (d *deviceGateway) turnStream(s *core, h http.Handler, c deviceConfig, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var id [16]byte
	if _, e := rand.Read(id[:]); e != nil {
		fail(w, 503, "unavailable", "Cannot allocate request ID")
		return
	}
	w.Header().Set("X-Request-ID", hex.EncodeToString(id[:]))
	opts, e := url.ParseQuery(r.URL.RawQuery)
	if e != nil {
		fail(w, 400, "invalid_turn_options", "Invalid query")
		return
	}
	for k, v := range opts {
		if len(v) == 1 && k == "execute" && v[0] == "false" {
			continue
		}
		if len(v) == 1 && k == "session_id" && mediaIDOK(v[0]) {
			continue
		}
		if len(v) == 1 && k == "engine" && (v[0] == "gemini" || v[0] == "gpt" || v[0] == "chatgpt") {
			continue
		}
		fail(w, 400, "invalid_turn_options", "Only session_id, engine and execute=false are supported")
		return
	}
	engine := opts.Get("engine")
	s.work(w, r, func(ctx context.Context) {
		start := time.Now()
		d.turnCount.Add(1)
		outcome := "error"
		provider := "chatgpt_voice"
		if engine == "gemini" {
			provider = "gemini_live"
		}
		defer func() {
			d.turnLastMS.Store(uint64(time.Since(start).Milliseconds()))
			logInfof("turn-stream: device=%s engine=%q outcome=%s provider=%s ms=%d", c.ID, engine, outcome, provider, time.Since(start).Milliseconds())
			s.events.record("turn", outcome, time.Since(start), c.ID, provider, "")
		}()
		if ctx.Err() != nil {
			fail(w, 408, "turn_cancelled", "Turn cancelled")
			return
		}
		audio, e := readSized(r.Body, r.ContentLength, maxAudio)
		if e != nil || validWav(audio, true) != nil {
			fail(w, 400, "invalid_audio", "Expected mono PCM16 16 kHz WAV, up to 20 seconds")
			return
		}
		reply, e := s.exchangeVoiceEngine(ctx, audio, h, engine)
		if ctx.Err() != nil {
			fail(w, 408, "turn_cancelled", "Turn cancelled")
			return
		}
		if e != nil {
			voiceFailure(w, e)
			return
		}
		if len(reply) > 2<<20 || validWav(reply, false) != nil {
			fail(w, 502, "voice_bridge_failed", "Invalid voice bridge reply")
			return
		}
		started := false
		send := func(kind string, value any) error {
			if !started {
				w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("X-Accel-Buffering", "no")
				started = true
			}
			b, e := json.Marshal(value)
			if e != nil {
				return e
			}
			if _, e = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, b); e != nil {
				return e
			}
			return http.NewResponseController(w).Flush()
		}
		if e = send("audio", map[string]any{"index": 0, "wav": reply}); e != nil {
			return
		}
		if send("completed", map[string]int{"chunks": 1}) == nil {
			d.turnOK.Add(1)
			outcome = "ok"
		}
	})
}
