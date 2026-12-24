package main

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

func (c *client) turnSupported(ctx context.Context) (bool, error) {
	var caps struct {
		Turn     bool
		Protocol int
	}
	e := c.json(ctx, "GET", "/capabilities", nil, &caps)
	if e != nil {
		var f apiFailure
		if errors.As(e, &f) && f.status == 404 {
			return false, nil
		}
		return false, e
	}
	return caps.Turn && caps.Protocol == 1, nil
}
func parseLocalAction(h http.Header, execute bool) (*deviceAction, error) {
	op := h.Get("X-YaGPT-Device-Operation")
	if op == "" {
		return nil, nil
	}
	if !execute || h.Get("X-YaGPT-Intent") != "device_action" {
		return nil, errors.New("unexpected device action")
	}
	out := &deviceAction{Type: "device", Operation: op}
	switch op {
	case "volume_set", "volume_up", "volume_down":
		v, e := strconv.Atoi(h.Get("X-YaGPT-Device-Value"))
		if e != nil {
			return nil, errors.New("invalid device value")
		}
		if op == "volume_set" && (v < 0 || v > 100) || op != "volume_set" && (v < 5 || v > 20) {
			return nil, errors.New("device value out of range")
		}
		out.Value = &v
	case "volume_get", "playback_stop", "playback_pause", "playback_resume", "playback_status", "status":
		if h.Get("X-YaGPT-Device-Value") != "" {
			return nil, errors.New("unexpected device value")
		}
	default:
		return nil, errors.New("unrecognized device action")
	}
	return out, nil
}
func (c *client) turn(ctx context.Context, b []byte, execute bool) ([]byte, error) {
	return c.turnSession(ctx, b, execute, "")
}
func (c *client) turnEngine(ctx context.Context, b []byte, execute bool, engine string) ([]byte, error) {
	if engine != "" && engine != "gemini" && engine != "gpt" {
		return nil, errors.New("invalid wake engine")
	}
	return c.turnSessionEngine(ctx, b, execute, "", engine)
}
func (c *client) turnSession(ctx context.Context, b []byte, execute bool, session string) ([]byte, error) {
	return c.turnSessionEngine(ctx, b, execute, session, "")
}
func (c *client) turnSessionEngine(ctx context.Context, b []byte, execute bool, session, engine string) ([]byte, error) {
	if !validWAV(b, true) {
		return nil, errors.New("invalid input WAV")
	}
	p := "/turn?execute=" + strconv.FormatBool(execute)
	if session != "" {
		if !opaqueJobID.MatchString(session) {
			return nil, errors.New("invalid dialogue ID")
		}
		p += "&session_id=" + session
	}
	if engine != "" {
		p += "&engine=" + engine
	}
	audio, h, e := c.requestFull(ctx, "POST", p, "audio/wav", b, maxOutput)
	if e != nil {
		return nil, e
	} // Never auto-replay a turn: a command may already be committed.
	if !strings.HasPrefix(h.Get("Content-Type"), "audio/wav") || !validWAV(audio, false) {
		return nil, errors.New("invalid response WAV")
	}
	a, e := parseLocalAction(h, execute)
	if e != nil {
		return nil, e
	}
	if a != nil {
		if ctx.Err() != nil || !micEnabled() {
			clear(audio)
			return nil, errors.New("mute or cancelled")
		}
		actual, e := c.executeDeviceAction(ctx, *a)
		if e != nil {
			clear(audio)
			return nil, e
		}
		clear(audio)
		return c.tts(ctx, actual) // Report actual device state, not the speculative server text.
	}
	return audio, nil
}
