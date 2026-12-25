package main

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeSynthVoice struct {
	fakeVoice
	text string
	err  error
}

func (f *fakeSynthVoice) Synthesize(ctx context.Context, text string) ([]byte, error) {
	f.text = text
	if f.err != nil {
		return nil, f.err
	}
	return turnWAV(), nil
}

func TestTTSHandlerUsesConfiguredProvider(t *testing.T) {
	c := testCore(t)
	fv := &fakeSynthVoice{}
	oldProvider := jarvisTTSProvider
	jarvisTTSProvider = func() voiceSynthesizer { return fv }
	t.Cleanup(func() { jarvisTTSProvider = oldProvider })
	w := call(c, "POST", "/v1/tts", `{"text":"  Привет, это объявление  "}`, true)
	if w.Code != 200 || w.Header().Get("Content-Type") != "audio/wav" || validWav(w.Body.Bytes(), false) != nil {
		t.Fatalf("tts: %d ct=%s len=%d", w.Code, w.Header().Get("Content-Type"), w.Body.Len())
	}
	if fv.text != "Привет, это объявление" {
		t.Fatalf("text=%q", fv.text)
	}
	r := httptest.NewRequest("POST", "/v1/tts", strings.NewReader(`{"text":"привет"}`))
	w2 := httptest.NewRecorder()
	c.handler().ServeHTTP(w2, r)
	if w2.Code != 401 {
		t.Fatalf("without token: %d", w2.Code)
	}
	for _, body := range []string{`{"text":""}`, `{"text":"   "}`, `{"text":"a\nb"}`, `{"text":"a","extra":1}`, `bad`, `{"text":"` + strings.Repeat("я", 601) + `"}`} {
		if w := call(c, "POST", "/v1/tts", body, true); w.Code != 400 {
			t.Fatalf("bad body rejected with %d", w.Code)
		}
	}
	fv.err = context.DeadlineExceeded
	if w := call(c, "POST", "/v1/tts", `{"text":"привет"}`, true); w.Code != 408 && w.Code != 502 {
		t.Fatalf("engine error: %d", w.Code)
	}
}

func TestTTSHandlerRequiresSynthesizer(t *testing.T) {
	c := testCore(t)
	// Even if the dialogue assistant could synthesize, Jarvis uses only the
	// explicit YAGPT_TTS_ENGINE provider; the dialogue choice is irrelevant.
	c.voice = &fakeSynthVoice{}
	t.Setenv("YAGPT_TTS_ENGINE", "")
	oldProvider := jarvisTTSProvider
	jarvisTTSProvider = func() voiceSynthesizer { return jarvisSynthesizer() }
	t.Cleanup(func() { jarvisTTSProvider = oldProvider })
	w := call(c, "POST", "/v1/tts", `{"text":"привет"}`, true)
	if w.Code != 503 || !strings.Contains(w.Body.String(), "tts_unavailable") {
		t.Fatalf("no synthesizer: %d %s", w.Code, w.Body.String())
	}
	if c.ttsReady() {
		t.Fatal("ttsReady without YAGPT_TTS_ENGINE")
	}
	t.Setenv("YAGPT_TTS_ENGINE", "gemini_live")
	if !c.ttsReady() || jarvisSynthesizer() == nil {
		t.Fatal("jarvis gemini tts provider not selected")
	}
	t.Setenv("YAGPT_TTS_ENGINE", "realtime_api")
	if jarvisSynthesizer() == nil {
		t.Fatal("jarvis realtime tts provider not selected")
	}
}
