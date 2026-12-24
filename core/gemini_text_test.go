package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGeminiTextProviderMock(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != "test-gemini-key" {
			http.Error(w, "auth", 401)
			return
		}
		switch {
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/models"):
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []any{
				map[string]any{"name": "models/gemini-4-live", "supportedGenerationMethods": []string{"generateContent", "bidiGenerateContent"}},
				map[string]any{"name": "models/gemini-live-1", "supportedGenerationMethods": []string{"bidiGenerateContent"}},
			}})
		case r.Method == "POST" && strings.Contains(r.URL.Path, "/models/gemini-4-live:generateContent"):
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			_ = json.NewEncoder(w).Encode(map[string]any{"candidates": []any{map[string]any{
				"content":      map[string]any{"parts": []any{map[string]any{"text": "Привет от Gemini"}}},
				"finishReason": "STOP",
			}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "gemini-key")
	if err := os.WriteFile(keyFile, []byte("test-gemini-key"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YAGPT_GEMINI_KEY_FILE", keyFile)
	t.Setenv("YAGPT_GEMINI_API_URL", srv.URL+"/v1beta")
	models, err := geminiModels(context.Background())
	if err != nil || len(models) != 1 || models[0] != "gemini-4-live" {
		t.Fatalf("models: %v %v", models, err)
	}
	ans, err := geminiAsk(context.Background(), "gemini-4-live", []message{{"system", "Ты ассистент"}, {"user", "привет"}})
	if err != nil || ans != "Привет от Gemini" {
		t.Fatalf("ask: %q %v", ans, err)
	}
	if gotBody["systemInstruction"] == nil || gotBody["contents"] == nil {
		t.Fatalf("request body: %v", gotBody)
	}
	c := testCore(t)
	found := false
	for _, p := range c.listProviders() {
		if p["id"] == "gemini" {
			found = true
			if p["available"] != true {
				t.Fatalf("gemini not available: %v", p)
			}
		}
	}
	if !found {
		t.Fatal("gemini provider missing")
	}
}
