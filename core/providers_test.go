package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestModelCatalog(t *testing.T) {
	tr := chatRT(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://api.openai.com/v1/models" || r.Header.Get("Authorization") != "Bearer mock" {
			t.Fatal("request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"models":[{"slug":"good","visibility":"list"},{"slug":"good","visibility":"list"},{"slug":"bad","visibility":"hidden"}]}`))}, nil
	})
	v, e := fetchSubscriptionModels(context.Background(), tr, "mock")
	if e != nil || len(v) != 1 || v[0] != "good" {
		t.Fatal(v, e)
	}
}
func TestCompatible(t *testing.T) {
	p := compatibleProvider{ID: "test", BaseURL: "https://example.invalid/v1", Models: []string{"model-one"}}
	tr := chatRT(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://example.invalid/v1/chat/completions" {
			t.Fatal("wrong location")
		}
		var q struct{ Model string }
		if json.NewDecoder(r.Body).Decode(&q) != nil || q.Model != "model-one" {
			t.Fatal("model")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"hi"},"finish_reason":"stop"}]}`))}, nil
	})
	v, e := p.ask(context.Background(), tr, "", "test")
	if e != nil || v != "hi" {
		t.Fatal(v, e)
	}
	if _, e = p.ask(context.Background(), tr, "wrong", "test"); e == nil {
		t.Fatal("accepted unavailable model")
	}
	path := filepath.Join(t.TempDir(), "providers.json")
	if os.WriteFile(path, []byte(`[{"id":"test","base_url":"https://example.invalid/v1","models":["m"]}]`), 0600) != nil {
		t.Fatal("write")
	}
	ps, e := loadProviders(path)
	if e != nil || len(ps) != 1 {
		t.Fatal(ps, e)
	}
}
