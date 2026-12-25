package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"
)

func TestGeminiLiveToolCallMock(t *testing.T) {
	var mu sync.Mutex
	toolQuery := ""
	toolResponseOK := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		write := func(v any) error {
			b, _ := json.Marshal(v)
			return c.Write(ctx, websocket.MessageText, b)
		}
		for {
			typ, msg, err := c.Read(ctx)
			if err != nil {
				return
			}
			if typ != websocket.MessageText {
				continue
			}
			var ev map[string]any
			if json.Unmarshal(msg, &ev) != nil {
				return
			}
			if _, ok := ev["setup"].(map[string]any); ok {
				_ = write(map[string]any{"setupComplete": map[string]any{}})
				continue
			}
			if ri, ok := ev["realtimeInput"].(map[string]any); ok {
				if _, ok := ri["audioStreamEnd"]; ok {
					_ = write(map[string]any{"toolCall": map[string]any{"functionCalls": []any{map[string]any{
						"id": "call-1", "name": "play_music", "args": map[string]any{"query": "джаз"},
					}}}})
				}
				continue
			}
			if tr, ok := ev["toolResponse"].(map[string]any); ok {
				if list, ok := tr["functionResponses"].([]any); ok && len(list) == 1 {
					if item, ok := list[0].(map[string]any); ok {
						if resp, ok := item["response"].(map[string]any); ok {
							mu.Lock()
							if resp["ok"] == true {
								toolResponseOK = true
							}
							mu.Unlock()
						}
					}
				}
				pcm := make([]byte, 12000)
				for i := 1; i < len(pcm); i += 2 {
					pcm[i] = 0x20
				}
				_ = write(map[string]any{"serverContent": map[string]any{
					"modelTurn": map[string]any{"parts": []any{map[string]any{"inlineData": map[string]any{
						"mimeType": "audio/pcm;rate=24000", "data": base64.StdEncoding.EncodeToString(pcm),
					}}}},
					"turnComplete": true,
				}})
			}
		}
	}))
	defer srv.Close()
	keyFile := filepath.Join(t.TempDir(), "gemini-key")
	if err := os.WriteFile(keyFile, []byte("test-key"), 0600); err != nil {
		t.Fatal(err)
	}
	g := &geminiVoice{keyPath: keyFile, endpoint: strings.Replace(srv.URL, "http", "ws", 1), model: "gemini-live-1", voice: "Puck", instructions: "test"}
	out, err := g.ExchangeWithTools(context.Background(), turnWAV(), func(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
		if name != "play_music" {
			return map[string]any{"ok": false}, nil
		}
		mu.Lock()
		toolQuery, _ = args["query"].(string)
		mu.Unlock()
		return map[string]any{"ok": true, "title": "Джаз"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, rate, err := wavPCM16(out); err != nil || rate != 16000 {
		t.Fatalf("reply: rate=%d err=%v", rate, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if toolQuery != "джаз" || !toolResponseOK {
		t.Fatalf("tool query=%q ok=%v", toolQuery, toolResponseOK)
	}
}

func TestFindMusicAndScore(t *testing.T) {
	if musicScore("джаз", "Джаз-клуб") != 80 || musicScore("джаз", "джаз") != 100 || musicScore("рок", "поп") != 0 {
		t.Fatal("score mismatch")
	}
	dir := t.TempDir()
	radio := filepath.Join(dir, "radio.json")
	entry := map[string]any{"id": "jazz", "label": "Джаз Радио", "url": "https://example.com/stream.mp3"}
	b, err := json.Marshal([]any{entry})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(radio, b, 0600); err != nil {
		t.Fatal(err)
	}
	kind, id, title := findMusic("джаз", filepath.Join(dir, "media"), radio)
	if kind != "radio" || id != "jazz" || title != "Джаз Радио" {
		t.Fatalf("find: %s %s %s", kind, id, title)
	}
	if kind, _, _ := findMusic("неизвестное", filepath.Join(dir, "media"), radio); kind != "" {
		t.Fatalf("unexpected match: %s", kind)
	}
}

func TestVoiceToolHomeControl(t *testing.T) {
	c := testCore(t)
	called := false
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+c.token {
			t.Fatal("unauthorized internal call")
		}
		switch r.URL.Path {
		case "/v1/ha/resolve":
			respond(w, 200, map[string]any{"entity_id": "light.bedroom", "action": "turn_on", "preview": true})
		case "/v1/ha/action":
			var body map[string]string
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["entity_id"] != "light.bedroom" || body["action"] != "turn_on" {
				t.Fatalf("unexpected action body: %v", body)
			}
			called = true
			respond(w, 200, map[string]any{"entity_id": "light.bedroom", "action": "turn_on", "accepted": true})
		default:
			t.Fatal(r.URL.Path)
		}
	})
	res, err := c.voiceTool(context.Background(), h, "home_control", map[string]any{"name": "свет в спальне", "action": "turn_on"})
	if err != nil || res["ok"] != true || !called || res["entity_id"] != "light.bedroom" {
		t.Fatalf("res=%v err=%v called=%v", res, err, called)
	}
}

func TestVoiceToolSetVolume(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	// Minimal core token shape is irrelevant here; turnLocal uses c.token.
	c := &core{token: token}
	called := 0
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/device/jobs" || r.Method != "POST" {
			t.Fatalf("unexpected call %s %s", r.Method, r.URL.Path)
		}
		var body struct {
			Operation    string `json:"operation"`
			Value        *int   `json:"value"`
			VolumeTarget string `json:"volume_target"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Operation != "volume_set" || body.Value == nil || *body.Value != 30 || body.VolumeTarget != "speech" {
			t.Fatalf("unexpected job: %+v", body)
		}
		called++
		w.WriteHeader(http.StatusCreated)
	})
	res, err := c.voiceTool(context.Background(), h, "set_volume", map[string]any{"value": float64(30)})
	if err != nil || res["ok"] != true || called != 1 {
		t.Fatalf("res=%v err=%v called=%d", res, err, called)
	}
	called = 0
	h2 := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Operation    string `json:"operation"`
			Value        *int   `json:"value"`
			VolumeTarget string `json:"volume_target"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Operation != "volume_set" || body.Value == nil || *body.Value != 45 || body.VolumeTarget != "music" {
			t.Fatalf("unexpected alias job: %+v", body)
		}
		called++
		w.WriteHeader(http.StatusCreated)
	})
	res, err = c.voiceTool(context.Background(), h2, "music_control", map[string]any{"action": "volume", "level": "45"})
	if err != nil || res["ok"] != true || called != 1 {
		t.Fatalf("alias res=%v err=%v called=%d", res, err, called)
	}
	h3 := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Operation    string `json:"operation"`
			Value        *int   `json:"value"`
			VolumeTarget string `json:"volume_target"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Operation != "volume_up" || body.Value == nil || *body.Value != 10 || body.VolumeTarget != "speech" {
			t.Fatalf("unexpected up job: %+v", body)
		}
		called++
		w.WriteHeader(http.StatusCreated)
	})
	res, err = c.voiceTool(context.Background(), h3, "music_control", map[string]any{"action": "volume_up"})
	if err != nil || res["ok"] != true || called != 2 {
		t.Fatalf("up res=%v err=%v called=%d", res, err, called)
	}
	if _, ok := volumeArg(map[string]any{"value": float64(101)}); ok {
		t.Fatal("out of range accepted")
	}
}
func TestVolumeTargetValidation(t *testing.T) {
	for _, p := range []jobRequest{
		{Operation: "volume_set", Value: func() *int { v := 30; return &v }(), VolumeTarget: "music"},
		{Operation: "volume_up", VolumeTarget: "alarm"},
		{Operation: "volume_get", VolumeTarget: "speech"},
	} {
		if !p.valid() {
			t.Fatalf("valid volume job refused: %+v", p)
		}
	}
	for _, p := range []jobRequest{
		{Operation: "volume_set", VolumeTarget: "radio"},
		{Operation: "status", VolumeTarget: "music"},
		{Operation: "say", Text: "hi", VolumeTarget: "speech"},
	} {
		if p.valid() {
			t.Fatalf("invalid volume target accepted: %+v", p)
		}
	}
}

func TestMusicControlNowPlayingAndModes(t *testing.T) {
	c := testCore(t)
	oldTrack, oldTitle := currentMusic()
	t.Cleanup(func() { setCurrentMusic(oldTrack, oldTitle) })
	setCurrentMusic(queueTrack{}, "")
	h404 := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) })
	res, err := c.voiceTool(context.Background(), h404, "music_control", map[string]any{"action": "now_playing"})
	if err != nil || res["ok"] != false || res["error"] != "nothing_playing" {
		t.Fatalf("empty now_playing: res=%v err=%v", res, err)
	}
	setCurrentMusic(queueTrack{Kind: "radio", ID: "a"}, "Радио Тест")
	res, err = c.voiceTool(context.Background(), h404, "music_control", map[string]any{"action": "now_playing"})
	if err != nil || res["ok"] != true || res["kind"] != "radio" || res["title"] != "Радио Тест" {
		t.Fatalf("now_playing: res=%v err=%v", res, err)
	}
	var calls []map[string]any
	hq := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/media/queue/action" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Fatalf("invalid body")
		}
		calls = append(calls, body)
		if shuffle, ok := body["shuffle"].(bool); ok {
			_ = json.NewEncoder(w).Encode(map[string]any{"cursor": queueCursor{Shuffle: shuffle, Repeat: "off"}})
			return
		}
		repeat, _ := body["repeat"].(string)
		_ = json.NewEncoder(w).Encode(map[string]any{"cursor": queueCursor{Repeat: repeat}})
	})
	res, err = c.voiceTool(context.Background(), hq, "music_control", map[string]any{"action": "repeat", "mode": "on"})
	if err != nil || res["ok"] != true || res["repeat"] != "all" || len(calls) != 1 || calls[0]["operation"] != "mode" || calls[0]["repeat"] != "all" {
		t.Fatalf("repeat on: res=%v err=%v calls=%v", res, err, calls)
	}
	res, err = c.voiceTool(context.Background(), hq, "music_control", map[string]any{"action": "repeat", "mode": "off"})
	if err != nil || res["ok"] != true || res["repeat"] != "off" || len(calls) != 2 {
		t.Fatalf("repeat off: res=%v err=%v", res, err)
	}
	res, err = c.voiceTool(context.Background(), hq, "music_control", map[string]any{"action": "shuffle", "mode": "on"})
	if err != nil || res["ok"] != true || res["shuffle"] != true || len(calls) != 3 || calls[2]["shuffle"] != true {
		t.Fatalf("shuffle on: res=%v err=%v calls=%v", res, err, calls)
	}
	res, err = c.voiceTool(context.Background(), hq, "music_control", map[string]any{"action": "repeat", "mode": "maybe"})
	if err != nil || res["ok"] != false || res["error"] != "invalid_mode" || len(calls) != 3 {
		t.Fatalf("invalid mode: res=%v err=%v calls=%d", res, err, len(calls))
	}
}
