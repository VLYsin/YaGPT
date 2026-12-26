package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func wakeTestCore(t *testing.T) *core {
	t.Helper()
	old, oldURL := dataDir, wakeASRURL
	dataDir = t.TempDir()
	t.Cleanup(func() { dataDir, wakeASRURL = old, oldURL })
	s := testCore(t)
	s.device = &deviceGateway{cfg: deviceConfig{ID: "test", Token: strings.Repeat("b", 64), Provider: "mock"}}
	return s
}

func postAudio(t *testing.T, s *core, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("POST", "/device/v1/"+path, bytes.NewReader(turnWAV()))
	r.Header.Set("X-Device-ID", s.device.cfg.ID)
	r.Header.Set("Authorization", "Bearer "+s.device.cfg.Token)
	w := httptest.NewRecorder()
	s.device.handler(s, s.handler()).ServeHTTP(w, r)
	return w
}

func TestWakeTFLiteThresholdAndProbe(t *testing.T) {
	s := wakeTestCore(t)
	var reply atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-Device-ID") != "" {
			t.Error("forwarded device credentials")
		}
		switch r.URL.Path {
		case "/wake/recognize":
			if r.Method != "POST" || r.Header.Get("Content-Type") != "audio/wav" {
				t.Error("wrong request")
			}
			fmt.Fprint(w, reply.Load().(string))
		case "/wake/healthz":
			if r.Method != "GET" || r.ContentLength != 0 {
				t.Error("health check sent data")
			}
			fmt.Fprint(w, `{"status":"ok","mode":"station","model":"/private/path/model.tflite","thresholds":[0,0.5,0.55],"mapping":{"1":"gemini","2":"gpt"},"extra":"private"}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	t.Setenv("YAGPT_WAKE_TFLITE_URL", server.URL+"/wake/recognize")
	if w := call(s, "PUT", "/v1/components", `{"wake":{"engine":"local_tflite","threshold":0.8}}`, true); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := call(s, "GET", "/v1/components/wake/status", "", false); w.Code != 401 {
		t.Fatal("unprotected probe")
	}
	if w := call(s, "GET", "/v1/components/wake/status", "", true); w.Code != 200 || strings.Contains(w.Body.String(), "private") || !strings.Contains(w.Body.String(), `"gpt":0.55`) {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, tc := range []struct {
		raw, kind string
		code      int
	}{
		{`{"kind":"gemini","score":0.7999,"text":"gpt","class":1}`, "", 200},
		{`{"kind":"gpt","score":0.8,"threshold":0.55,"class":2}`, "gpt", 200},
		{`{"kind":"gemini","score":0.81,"threshold":0.97}`, "", 200},
		{`{"kind":"","score":0.89,"class":2,"text":"gemini"}`, "", 200},
		{`{"kind":"snooze","score":0.4,"threshold":0.4}`, "snooze", 200},
		{`{"kind":"unknown","score":1}`, "", 200},
		{`{"kind":"gemini"}`, "", 502},
		{`{"kind":"gemini","score":1.1}`, "", 502},
	} {
		reply.Store(tc.raw)
		w := postAudio(t, s, "wake-check")
		var v struct{ Kind, Text string }
		if w.Code != tc.code || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Kind != tc.kind || v.Text != "" {
			t.Fatalf("%s: %d %s", tc.raw, w.Code, w.Body.String())
		}
	}
}

func TestWakeNoTranscriptLoggingOrSilentFallback(t *testing.T) {
	s := wakeTestCore(t)
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		fmt.Fprint(w, `{"text":"gemini privatephrase"}`)
	}))
	defer server.Close()
	wakeASRURL = server.URL + "/recognize"
	var logs bytes.Buffer
	writer := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(writer)
	w := postAudio(t, s, "wake-check")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"kind":"gemini"`) || strings.Contains(logs.String(), "privatephrase") {
		t.Fatal("Vosk match failed or transcript logged")
	}
	if err := os.WriteFile(filepath.Join(dataDir, "components.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if w = postAudio(t, s, "wake-check"); w.Code != 503 || count.Load() != 1 {
		t.Fatal("bad config silently routed audio")
	}
}

func TestWakeNoRedirectOfAudio(t *testing.T) {
	s := wakeTestCore(t)
	var forwarded atomic.Bool
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { forwarded.Store(true) }))
	defer dst.Close()
	srv := httptest.NewServer(http.RedirectHandler(dst.URL, 307))
	defer srv.Close()
	wakeASRURL = srv.URL + "/recognize"
	for _, path := range []string{"speech-check", "wake-check"} {
		if w := postAudio(t, s, path); w.Code != 502 || forwarded.Load() {
			t.Fatal("followed redirect", path, w.Code)
		}
	}
}
