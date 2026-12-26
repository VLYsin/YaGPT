package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/coder/websocket"
)

func TestManualVoiceCheckIsMinimal(t *testing.T) {
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.URL.Path == "/unauthorized" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/limited" {
			w.WriteHeader(429)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		_, msg, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		var input struct {
			Setup map[string]any `json:"setup"`
		}
		if json.Unmarshal(msg, &input) != nil || input.Setup["model"] == nil || input.Setup["tools"] != nil || input.Setup["systemInstruction"] != nil || strings.Contains(string(msg), "private-instruction") {
			t.Error("quota probe must not send instructions or tools")
		}
		response := `{"setupComplete":{}}`
		if r.URL.Path == "/full" {
			response = `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"private-quota-text"}}`
		}
		if r.URL.Path == "/invalid" {
			response = `{"setupComplete":null,"error":{"code":403,"status":"PERMISSION_DENIED","message":"private-quota-text"}}`
		}
		_ = conn.Write(r.Context(), websocket.MessageText, []byte(response))
	}))
	defer server.Close()
	file := filepath.Join(t.TempDir(), "fixture")
	if err := os.WriteFile(file, []byte("private-fixture-key"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YAGPT_GEMINI_KEY_FILE", file)
	t.Setenv("YAGPT_GEMINI_INSTRUCTIONS", "private-instruction")
	t.Setenv("YAGPT_VOICE_BRIDGE", "0")
	root := "ws" + strings.TrimPrefix(server.URL, "http")
	t.Setenv("YAGPT_GEMINI_WS_URL", root+"/ok")
	c := testCore(t)
	for _, p := range []string{"/v1/status", "/v1/voice/gemini/status", "/v1/voice/bridge/status?engine=gpt"} {
		if w := call(c, "GET", p, "", true); w.Code != 200 {
			t.Fatal("local status failed")
		}
	}
	if call(c, "GET", "/v1/voice/quota", "", false).Code != 401 || count.Load() != 0 {
		t.Fatal("unsolicited probe")
	}
	for n, tc := range []struct{ path, status string }{{"/unauthorized", "auth_failed"}, {"/limited", "rate_limited"}, {"/full", "quota_exceeded"}, {"/invalid", "auth_failed"}, {"/ok", "ok"}} {
		t.Setenv("YAGPT_GEMINI_WS_URL", root+tc.path)
		w := call(c, "GET", "/v1/voice/quota", "", true)
		var out struct {
			Gemini struct{ Status, Message string }
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Gemini.Status != tc.status || count.Load() != int32(n+1) {
			t.Errorf("%s unexpected status or number of connections", tc.path)
		}
		if strings.Contains(w.Body.String(), "private-") || strings.Contains(out.Gemini.Message, "квота не исчерпана") {
			t.Error("exposed provider text or inferred a balance from setup")
		}
	}
}

func TestVoiceErrorLabels(t *testing.T) {
	err := errors.New("URL includes a private fixture credential")
	if voiceFailureLabel(err, nil) != "provider_error" || voiceFailureLabel(err, &http.Response{StatusCode: 429}) != "http_429" ||
		voiceFailureLabel(context.DeadlineExceeded, nil) != "timeout" || voiceFailureLabel(context.Canceled, nil) != "cancelled" ||
		voiceProviderCode("quota secret") != "unknown" || voiceProviderCode("RESOURCE_EXHAUSTED") != "resource_exhausted" {
		t.Fatal("unexpected failure mapping")
	}
}
