package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestWakeAllowedTelemetry(t *testing.T) {
	for _, kv := range []string{`"wake_event":"played","wake_listener":"local_go"`, `"wake_listener":"model_error"`, `"wake_listener":"native_owner"`} {
		if _, err := parseTelemetry([]byte(`{"client_version":"0.8.5",` + kv + "}")); err != nil {
			t.Fatal(err)
		}
	}
	for _, kv := range []string{`"wake_event":"some private text"`, `"wake_listener":"path"`, `"wake_listener":false`, `"wake_listener":"server","wake_listener":"local_go"`} {
		if _, err := parseTelemetry([]byte(`{"client_version":"0.8.5",` + kv + "}")); err == nil {
			t.Fatal("unexpectedly accepted:", kv)
		}
	}
}

func TestWakeDisabledHeartbeat(t *testing.T) {
	tel, err := parseTelemetry([]byte(`{"client_version":"0.8.5","wake_listener":"disabled","mic_muted":false}`))
	if err != nil || tel.WakeListener != "disabled" || tel.Muted == nil || *tel.Muted {
		t.Fatal("disabled background recognition is independent of hardware mute")
	}
}

func TestWakeNameAndQuestionTiming(t *testing.T) {
	s := wakeTestCore(t)
	var reply atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, reply.Load().(string))
	}))
	defer srv.Close()
	t.Setenv("YAGPT_WAKE_TFLITE_URL", srv.URL+"/recognize")
	if w := call(s, "PUT", "/v1/components", `{"wake":{"engine":"local_tflite","threshold":0.65}}`, true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, tc := range []struct {
		fields, kind, extra string
		code                int
	}{
		{`"score":0.8,"name_ms":1200,"tail_ms":200`, "gemini", "true", 200},
		{`"score":0.8,"name_ms":800,"tail_ms":190`, "gemini", "false", 200},
		{`"score":0.8,"name_ms":1210,"tail_ms":500`, "", "", 200},
		{`"score":0.6,"name_ms":800,"tail_ms":500`, "", "", 200},
		{`"score":0.8`, "gemini", "", 200},
		{`"score":0.8,"name_ms":2`, "", "", 502},
		{`"score":0.8,"name_ms":2,"tail_ms":-3`, "", "", 502},
	} {
		reply.Store(`{"kind":"gemini",` + tc.fields + "}")
		w := postAudio(t, s, "wake-check")
		var got struct {
			Kind  string
			Extra json.RawMessage `json:"has_question"`
		}
		if w.Code != tc.code || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Kind != tc.kind || string(got.Extra) != tc.extra {
			t.Fatalf("%v: %d %s", tc, w.Code, w.Body.String())
		}
	}
	reply.Store(`{"status":"ok"}`)
	if w := call(s, "GET", "/v1/components/wake/status", "", true); w.Code != 502 || !strings.Contains(w.Body.String(), "wake_engine_mismatch") {
		t.Fatal("wrong engine reported ready")
	}
}
