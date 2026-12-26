package main

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestVoiceLogsDoNotEchoUntrustedText(t *testing.T) {
	var logs bytes.Buffer
	writer, prev := log.Writer(), currentLogLevel.Load()
	log.SetOutput(&logs)
	currentLogLevel.Store(int32(levelDebug))
	defer func() { log.SetOutput(writer); currentLogLevel.Store(prev) }()

	// A provider can include an arbitrary request detail in a status field
	// or websocket close reason. No real key, question or device is used.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, e := websocket.Accept(w, r, nil)
		if e != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		if _, _, e = conn.Read(ctx); e != nil {
			return
		}
		if r.URL.Path == "/setup" {
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"error":{"code":429,"status":"private-test-key","message":"private-request"}}`))
			return
		}
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"setupComplete":{}}`))
		for {
			_, msg, e := conn.Read(ctx)
			if e != nil {
				return
			}
			if bytes.Contains(msg, []byte("audioStreamEnd")) {
				_ = conn.Close(websocket.StatusInternalError, "private-close-reason")
				return
			}
		}
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "fake-key")
	if err := os.WriteFile(path, []byte("private-test-key"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"/setup", "/audio"} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		v := geminiVoice{keyPath: path, model: "test", voice: "Puck", endpoint: strings.Replace(srv.URL, "http", "ws", 1) + part}
		_, err := v.exchangeOnce(ctx, turnWAV(), nil)
		cancel()
		if err == nil {
			t.Fatal("expected provider failure")
		}
	}
	s := announcementCore(t)
	s.device.cfg.ID = "private-test-device"
	for _, route := range []string{"turn", "turn-stream"} {
		if w := postAudio(t, s, route); w.Code != 200 {
			t.Fatalf("fixture %s %d", route, w.Code)
		}
	}
	for _, part := range []string{"private-test-key", "private-request", "private-close-reason", "private-test-device"} {
		if strings.Contains(logs.String(), part) {
			t.Error("private data reached voice log")
		}
	}
	for _, part := range []string{"code=429", "exchange ended", "turn:", "turn-stream:", "outcome=", "ms="} {
		if !strings.Contains(logs.String(), part) {
			t.Errorf("missing safe diagnostics %q", part)
		}
	}
}
