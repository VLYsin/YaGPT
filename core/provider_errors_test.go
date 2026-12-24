package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSubscriptionStreamDiagnosticFixtures(t *testing.T) {
	const private = "do-not-expose-synthetic-secret"
	tests := []struct {
		name, model, catalog, body, ctype, code, want string
		status                                        int
		calls                                         int
	}{
		{"catalog-denied", "visible", `{"detail":"` + private + `"}`, "", "", "provider_permission_denied", "", 403, 1},
		{"unavailable-model", "removed", `{"models":[{"slug":"visible","visibility":"list"}]}`, "", "", "model_unavailable", "", 0, 1},
		{"direct-admission", "visible", `{"models":[{"slug":"visible","visibility":"list"}]}`, `{"detail":"` + private + `"}`, "application/json", "provider_permission_denied", "", 403, 2},
		{"usage-limit-http", "visible", `{"models":[{"slug":"visible","visibility":"list"}]}`, `{"error":{"code":"subscription_sharing_usage_limit_exceeded","message":"` + private + `"}}`, "application/json", "subscription_sharing_usage_limit_exceeded", "", 429, 2},
		{"usage-limit-stream", "visible", `{"models":[{"slug":"visible","visibility":"list"}]}`, "data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"code\":\"subscription_sharing_usage_unavailable\",\"message\":\"" + private + "\"}}}\n\n", "text/event-stream", "subscription_sharing_usage_unavailable", "", 200, 2},
		{"completed-with-deltas", "visible", `{"models":[{"slug":"visible","visibility":"list"}]}`, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"Привет\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"Привет\"}]}]}}\n\n", "text/event-stream", "", "Привет", 200, 2},
		{"completed-without-deltas", "", `{"models":[{"slug":"hidden","visibility":"hide"},{"slug":"visible","visibility":"list"}]}`, "event: response.completed\r\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"Готово\"}]}]}}\r\n\r\n", "text/event-stream", "", "Готово", 200, 2},
		{"completed-json", "visible", `{"models":[{"slug":"visible","visibility":"list"}]}`, `{"object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"fallback"}]}]}`, "application/json", "", "fallback", 200, 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			tr := streamTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Host != "api.openai.com" || r.URL.Scheme != "https" || r.Header.Get("Authorization") != "Bearer synthetic-oauth" {
					t.Fatal("wrong host or token")
				}
				if calls == 1 {
					if r.Method != "GET" || r.URL.Path != "/v1/models" {
						t.Fatal("wrong catalog route")
					}
					status := 200
					if tc.name == "catalog-denied" {
						status = 403
					}
					return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(tc.catalog)), Header: http.Header{"X-Request-Id": []string{"req_catalog_test"}}}, nil
				}
				if calls > 2 || r.Method != "POST" || r.URL.Path != "/v1/responses" {
					t.Fatal("wrong response route or unexpected retry")
				}
				var payload map[string]json.RawMessage
				if e := json.NewDecoder(r.Body).Decode(&payload); e != nil {
					t.Fatal(e)
				}
				if len(payload) != 5 || string(payload["model"]) != `"visible"` || string(payload["store"]) != "false" || string(payload["stream"]) != "true" {
					t.Fatal("wrong SIWC parameters")
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body)), Header: http.Header{"Content-Type": []string{tc.ctype}, "X-Request-Id": []string{"req_response_test"}}}, nil
			})
			var emitted strings.Builder
			out, e := streamSubscription(context.Background(), tr, chatProfile{AccessToken: "synthetic-oauth"}, tc.model, []message{{"user", "fixture"}}, func(s string) error { emitted.WriteString(s); return nil })
			if calls != tc.calls {
				t.Fatalf("unexpected calls: %d", calls)
			}
			if tc.code != "" {
				if e == nil {
					t.Fatal("provider failure accepted")
				}
				_, code, message := providerPublic(e)
				if code != tc.code || strings.Contains(message, private) || strings.Contains(e.Error(), private) {
					t.Fatalf("wrong safe error: %v %s %s", e, code, message)
				}
			} else if e != nil || out != tc.want || emitted.String() != tc.want {
				t.Fatalf("out=%q emitted=%q error=%v", out, emitted.String(), e)
			}
		})
	}
}

func TestProviderErrorEntryPoint(t *testing.T) {
	for _, tc := range []struct {
		name, upstreamBody, expectedCode string
		upstreamStatus, localStatus      int
		stream                           bool
	}{
		{"direct403", `{"detail":"not-allowed private-fixture"}`, "provider_permission_denied", 403, 403, false},
		{"partial", "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\ndata: {\"error\":{\"message\":\"private-fixture\"}}\n\n", "provider_incomplete", 200, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/chat/completions" {
					t.Error("unexpected fixture route")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(tc.upstreamStatus)
				_, _ = io.WriteString(w, tc.upstreamBody)
			}))
			defer upstream.Close()
			c := testCore(t)
			c.providers = map[string]compatibleProvider{"fixture": {ID: "fixture", BaseURL: upstream.URL, Models: []string{"fixture-model"}}}
			w := call(c, "POST", "/v1/chat/stream", `{"provider":"fixture","model":"fixture-model","text":"synthetic question"}`, true)
			if w.Code != tc.localStatus || !strings.Contains(w.Body.String(), tc.expectedCode) || strings.Contains(w.Body.String(), "private-fixture") {
				t.Fatalf("unsafe or wrong route response: %d %s", w.Code, w.Body.String())
			}
			if tc.stream && (!strings.Contains(w.Body.String(), "event: delta") || !strings.Contains(w.Body.String(), "event: error") || strings.Contains(w.Body.String(), "event: completed")) {
				t.Fatal("partial stream not terminated correctly")
			}
		})
	}
}
func TestProviderUnknownCodeAndCancellation(t *testing.T) {
	res := &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"sk-private-fixture","message":"hidden"}}`)), Header: http.Header{"X-Request-Id": []string{"sk-private-fixture"}}}
	e := httpProviderFailure(res, "inference")
	_, code, message := providerPublic(e)
	if code != "provider_permission_denied" || strings.Contains(message, "private-fixture") || strings.Contains(message, "hidden") {
		t.Fatal("provider data leaked")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e := providerNetworkFailure(ctx, errors.New("private-fixture"), "catalog"); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}
