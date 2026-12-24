package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

type turnVoiceMock struct {
	reply []byte
	err   error
	calls int
}

func (m *turnVoiceMock) Exchange(ctx context.Context, b []byte) ([]byte, error) {
	m.calls++
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if m.err != nil {
		return nil, m.err
	}
	if m.reply == nil {
		return turnWAV(), nil
	}
	return m.reply, nil
}
func (m *turnVoiceMock) Ready(context.Context) bool { return true }
func turnWAV() []byte {
	b := make([]byte, 44+3200)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], 16000)
	binary.LittleEndian.PutUint32(b[28:], 32000)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], 3200)
	return b
}
func TestDeviceTurnBridge(t *testing.T) {
	c := testCore(t)
	d := &deviceGateway{cfg: deviceConfig{ID: "station", Token: "secret", Provider: "chatgpt", Timezone: "Europe/Moscow"}}
	v := &turnVoiceMock{}
	c.voice = v
	h := d.handler(c, c.handler())
	run := func(path string, data []byte, ctx context.Context) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/device/v1/turn"+path, bytes.NewReader(data)).WithContext(ctx)
		r.Header.Set("X-Device-ID", "station")
		r.Header.Set("Authorization", "Bearer secret")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	ids := map[string]bool{}
	for _, opt := range []string{"", "?execute=true", "?execute=false", "?session_id=" + strings.Repeat("a", 32)} {
		w := run(opt, turnWAV(), context.Background())
		id := w.Header().Get("X-Request-ID")
		if w.Code != 200 || w.Header().Get("X-YaGPT-Provider") != "chatgpt_voice" || w.Header().Get("X-YaGPT-Intent") != "chat" || len(id) != 32 || ids[id] || validWav(w.Body.Bytes(), false) != nil {
			t.Fatalf("%s: %v %d %s", opt, w.Header(), w.Code, w.Body.String())
		}
		ids[id] = true
	}
	for _, opt := range []string{"?provider=chatgpt", "?execute=maybe", "?session_id=bad"} {
		if w := run(opt, turnWAV(), context.Background()); w.Code != 400 {
			t.Fatalf("%s: %d", opt, w.Code)
		}
	}
	if w := run("", []byte("bad"), context.Background()); w.Code != 400 {
		t.Fatal(w.Code)
	}
	c.busy <- struct{}{}
	if w := run("", turnWAV(), context.Background()); w.Code != 429 {
		t.Fatal(w.Code)
	}
	<-c.busy
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if w := run("", turnWAV(), ctx); w.Code != 408 {
		t.Fatal(w.Code)
	}
	for _, tc := range []struct {
		err  error
		code int
		slug string
	}{
		{errVoiceBridgeUnavailable, 503, "voice_bridge_unavailable"},
		{errVoiceBridgeTimeout, 504, "voice_bridge_timeout"},
		{errVoiceBridgeNoSpeech, 422, "no_speech"},
		{errors.New("boom"), 502, "voice_failed"},
	} {
		v.err = tc.err
		w := run("", turnWAV(), context.Background())
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.slug) {
			t.Fatalf("%v: %d %s", tc.err, w.Code, w.Body.String())
		}
	}
	v.err = nil
	v.reply = []byte("not a wav")
	if w := run("", turnWAV(), context.Background()); w.Code != 502 {
		t.Fatal(w.Code)
	}
	if v.calls != 9 {
		t.Fatalf("unexpected bridge calls: %d", v.calls)
	}
	if d.turnOK.Load() != 4 {
		t.Fatalf("unexpected completed turns: %d", d.turnOK.Load())
	}
}
