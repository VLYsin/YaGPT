package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestWakeModeIsolation(t *testing.T) {
	s := wakeTestCore(t)
	var seen atomic.Value
	var kind atomic.Value
	kind.Store("gemini")
	helper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != "/recognize" {
			t.Error("forwarded device query")
		}
		seen.Store(r.Header.Get("X-YaGPT-Wake-Mode"))
		fmt.Fprintf(w, "{\"score\":0.95,\"kind\":%q,\"name_ms\":600,\"tail_ms\":550}", kind.Load())
	}))
	defer helper.Close()
	t.Setenv("YAGPT_WAKE_TFLITE_URL", helper.URL+"/recognize")
	if w := call(s, "PUT", "/v1/components", `{"wake":{"engine":"local_tflite","threshold":0.65}}`, true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, tc := range []struct {
		query, mode, detected, result string
		code                          int
	}{
		{"", "", "gemini", "gemini", 200},
		{"?mode=idle", "idle", "gemini", "gemini", 200},
		{"?mode=ring", "ring", "gemini", "", 200},
		{"?mode=ring", "ring", "gpt", "", 200},
		{"?mode=ring", "ring", "resume", "", 200},
		{"?mode=ring", "ring", "stop", "stop", 200},
		{"?mode=ring", "ring", "snooze", "snooze", 200},
		{"?mode=idle&mode=ring", "none", "stop", "", 400},
		{"?mode=invalid", "none", "stop", "", 400},
		{"?mode=", "none", "stop", "", 400},
	} {
		seen.Store("none")
		kind.Store(tc.detected)
		w := postAudio(t, s, "wake-check"+tc.query)
		if w.Code != tc.code || seen.Load() != tc.mode || tc.code == 200 && !strings.Contains(w.Body.String(), `"kind":"`+tc.result+`"`) || tc.result == "" && strings.Contains(w.Body.String(), "has_question") {
			t.Errorf("%+v => mode=%s status=%d body=%s", tc, seen.Load(), w.Code, w.Body.String())
		}
	}
}
