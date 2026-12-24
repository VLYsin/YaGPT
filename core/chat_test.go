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
	"time"
)

type chatRT func(*http.Request) (*http.Response, error)

func (f chatRT) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestChatTransport(t *testing.T) {
	for _, completed := range []bool{false, true} {
		calls := 0
		tr := chatRT(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.Host != "api.openai.com" || r.URL.Scheme != "https" || r.Header.Get("Authorization") != "Bearer mock" {
				t.Fatal("request scope")
			}
			h := make(http.Header)
			data := ""
			switch calls {
			case 1:
				if r.Method != "GET" || r.URL.Path != "/v1/models" {
					t.Fatal("catalog request")
				}
				data = `{"models":[{"slug":"hidden","visibility":"hide","metadata":"` + strings.Repeat("x", 950000) + `"},{"slug":"visible","visibility":"list"}]}`
			case 2:
				if r.Method != "POST" || r.URL.Path != "/v1/responses" {
					t.Fatal("inference request")
				}
				var body struct {
					Model         string
					Store, Stream bool
					Tools         []any
					Input         []struct{ Role, Content string }
				}
				if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "visible" || body.Store || !body.Stream || len(body.Tools) > 0 || len(body.Input) != 1 || body.Input[0].Role != "user" || body.Input[0].Content != "test" {
					t.Fatal("wrong inference body")
				}
				h.Set("Content-Type", "text/event-stream")
				data = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\r\n\r\n"
				if completed {
					data += "data: {\"type\":\"response.completed\"}\n\n"
				}
			default:
				t.Fatal("unexpected request")
			}
			return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(data))}, nil
		})
		answer, e := askChatTransport(context.Background(), tr, chatProfile{AccessToken: "mock"}, "test")
		if completed && (e != nil || answer != "hi") || !completed && (e == nil || answer != "") {
			t.Fatalf("completed=%t answer=%q err=%v", completed, answer, e)
		}
	}
}
func TestChatProfile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profile")
	payload, _ := json.Marshal(chatProfile{AccessToken: "mock", ExpiresAt: time.Now().Add(time.Hour)})
	if e := os.WriteFile(path, payload, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := loadChatProfile(path); e != nil {
		t.Fatal(e)
	}
	link := filepath.Join(dir, "link")
	if e := os.Symlink(path, link); e != nil {
		t.Fatal(e)
	}
	if _, e := loadChatProfile(link); e == nil {
		t.Fatal("accepted symlink")
	}
	if e := os.Chmod(path, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e := loadChatProfile(path); e == nil {
		t.Fatal("accepted unsafe mode")
	}
}

func TestChatResponses(t *testing.T) {
	for _, tc := range []struct {
		typ, body string
		ok        bool
	}{
		{"application/json", `{"object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}]}`, true},
		{"application/json", `{"error":{"code":"subscription_sharing_usage_limit_exceeded"}}`, false},
		{"application/json", `{"object":"response","status":"incomplete","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}]}`, false},
		{"text/html", "<html>not an answer</html>", false},
		{"application/octet-stream", `data: {"type":"response.output_text.delta","delta":"hi"}

data: {"type":"response.completed"}

`, true},
	} {
		answer, e := readChatResponse(tc.typ, strings.NewReader(tc.body))
		if tc.ok != (e == nil) || (tc.ok && answer != "hi") {
			t.Fatalf("type=%s success=%t error=%v", tc.typ, tc.ok, e)
		}
	}
}
