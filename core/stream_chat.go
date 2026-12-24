package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var errChatStream = errors.New("incomplete or unavailable provider stream")

// readDeltaStream releases each complete SSE frame before reading the next one.
func readDeltaStream(ctx context.Context, r io.Reader, responses bool, emit func(string) error) (string, error) {
	scan := bufio.NewScanner(io.LimitReader(r, 4<<20))
	scan.Buffer(make([]byte, 4096), 256<<10)
	var frame, out strings.Builder
	stopped := false
	for scan.Scan() {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		line := scan.Text()
		if strings.HasPrefix(line, "data:") {
			if frame.Len()+len(line) > 256<<10 {
				return "", errChatStream
			}
			if frame.Len() > 0 {
				frame.WriteByte('\n')
			}
			frame.WriteString(strings.TrimPrefix(line[5:], " "))
			continue
		}
		if line != "" || frame.Len() == 0 {
			continue
		}
		raw := frame.String()
		frame.Reset()
		if !utf8.ValidString(raw) {
			return "", errChatStream
		}
		delta := ""
		done := false
		if responses {
			var v struct {
				Type, Delta, Code string
				Error             struct{ Code string }
				Response          struct {
					Status string
					Error  struct{ Code string }
					Output []struct {
						Type    string
						Role    string
						Content []struct{ Type, Text string }
					}
				}
			}
			if json.Unmarshal([]byte(raw), &v) != nil || v.Type == "" {
				return "", errChatStream
			}
			switch v.Type {
			case "response.output_text.delta":
				delta = v.Delta
			case "response.completed":
				if v.Response.Status != "" && v.Response.Status != "completed" {
					return "", failure("provider_incomplete", "Модель завершила запрос без полного ответа.", "stream", 502)
				}
				// Some successful streams contain the completed output but no text deltas.
				// Use it once, never duplicate already emitted fragments.
				if out.Len() == 0 {
					var completedText strings.Builder
					for _, item := range v.Response.Output {
						if item.Type != "message" || item.Role != "assistant" {
							continue
						}
						for _, part := range item.Content {
							if part.Type == "output_text" {
								if completedText.Len()+len(part.Text) > 16384 {
									return "", errChatStream
								}
								completedText.WriteString(part.Text)
							}
						}
					}
					delta = completedText.String()
				}
				done = true
			case "error", "response.failed", "response.incomplete":
				for _, code := range []string{v.Response.Error.Code, v.Error.Code, v.Code} {
					if p := subscriptionCodeFailure(code, "stream"); p != nil {
						return "", p
					}
				}
				return "", failure("provider_incomplete", "Модель завершила запрос без полного ответа. Попробуй обновить модель и повторить запрос.", "stream", 502)
			}
		} else if raw == "[DONE]" {
			if !stopped {
				return "", errChatStream
			}
			done = true
		} else {
			var v struct {
				Error   json.RawMessage
				Choices []struct {
					Index  int
					Delta  struct{ Content string }
					Finish string `json:"finish_reason"`
				}
			}
			if json.Unmarshal([]byte(raw), &v) != nil || v.Choices == nil || len(v.Choices) > 1 || (len(v.Error) > 0 && string(v.Error) != "null") {
				return "", errChatStream
			}
			if len(v.Choices) == 1 {
				c := v.Choices[0]
				if stopped || c.Index != 0 || (c.Finish != "" && c.Finish != "stop") {
					return "", errChatStream
				}
				delta = c.Delta.Content
				stopped = c.Finish == "stop"
			}
		}
		if delta != "" {
			if out.Len()+len(delta) > 16384 {
				return "", errChatStream
			}
			if err := emit(delta); err != nil {
				return "", err
			}
			out.WriteString(delta)
		}
		if done {
			if strings.TrimSpace(out.String()) == "" {
				return "", failure("provider_empty_answer", "Модель не вернула текстовый ответ.", "stream", 502)
			}
			return out.String(), nil
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return "", errChatStream
}

func upstreamChatStream(ctx context.Context, tr http.RoundTripper, url, key string, body any, responses bool, emit func(string) error) (string, error) {
	b, e := json.Marshal(body)
	if e != nil {
		return "", errChatStream
	}
	req, e := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(b))
	if e != nil {
		return "", errChatStream
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := http.Client{Transport: tr, Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		return "", providerNetworkFailure(ctx, e, "inference")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", httpProviderFailure(res, "inference")
	}
	typ, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if responses && typ == "application/json" {
		answer, e := readChatResponse(res.Header.Get("Content-Type"), res.Body)
		if e != nil {
			return "", failure("provider_incomplete", "Провайдер не вернул завершённый текстовый ответ.", "stream", 502).withHTTP(res)
		}
		if e = emit(answer); e != nil {
			return "", e
		}
		return answer, nil
	}
	if typ != "text/event-stream" && typ != "application/octet-stream" {
		return "", failure("provider_stream_format", "Сервер провайдера не открыл поток ответа ожидаемого формата.", "stream", 502).withHTTP(res)
	}
	answer, e := readDeltaStream(ctx, res.Body, responses, emit)
	if e == errChatStream {
		return "", failure("provider_incomplete", "Соединение оборвалось или провайдер не завершил поток.", "stream", 502).withHTTP(res)
	}
	var p *providerFailure
	if errors.As(e, &p) {
		return "", p.withHTTP(res)
	}
	return answer, e
}

// streamSubscription uses only the official SIWC catalog and Responses API.
// A missing model may select the first visible model on an explicit default request;
// an explicitly selected unavailable model never silently falls back.
func streamSubscription(ctx context.Context, tr http.RoundTripper, profile chatProfile, m string, v []message, emit func(string) error) (string, error) {
	if e := validateMessages(v); e != nil {
		return "", e
	}
	models, e := fetchSubscriptionModels(ctx, tr, profile.AccessToken)
	if e != nil {
		return "", e
	}
	if m == "" && len(models) > 0 {
		m = models[0]
	}
	if m == "" || !slices.Contains(models, m) {
		return "", failure("model_unavailable", "Модель недоступна в каталоге выбранного аккаунта. Обнови список моделей и выбери доступную.", "catalog", 400)
	}
	return upstreamChatStream(ctx, tr, "https://api.openai.com/v1/responses", profile.AccessToken, map[string]any{"model": m, "input": v, "store": false, "stream": true, "instructions": personaResponses(ctx, "Отвечай кратко и естественно для чтения вслух. Не утверждай, что можешь управлять устройствами.")}, true, emit)
}

func (s *core) streamAnswer(ctx context.Context, p, m string, v []message, emit func(string) error) (string, error) {
	ctx = s.persona.bind(ctx, p)
	if e := validateMessages(v); e != nil {
		return "", e
	}
	switch p {
	case "mock":
		// Emit each fragment at its source; never split UTF-8 bytes.
		parts := []string{"Тестовый ответ YaGPT Core. ", "Вы сказали: ", v[len(v)-1].Content}
		for _, part := range parts {
			if e := ctx.Err(); e != nil {
				return "", e
			}
			if e := emit(part); e != nil {
				return "", e
			}
		}
		return strings.Join(parts, ""), nil
	case "chatgpt":
		profile, e := freshAccess(ctx, dataDir+"/oauth")
		if e != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", failure("provider_auth_unavailable", "Нет действующего разрешения ChatGPT или обновление сессии временно недоступно. Проверь статус входа.", "auth", 409)
		}
		return streamSubscription(ctx, subscriptionTransport, profile, m, v, emit)
	case "gemini":
		answer, e := geminiAsk(ctx, m, v)
		if e != nil {
			return "", e
		}
		if e = emit(answer); e != nil {
			return "", e
		}
		return answer, nil
	default:
		provider, ok := s.providers[p]
		if !ok {
			return "", errChatStream
		}
		if _, e := provider.selectModel(m); e != nil {
			return "", errChatStream
		}
		key, e := provider.key()
		if e != nil {
			return "", errChatStream
		}
		return upstreamChatStream(ctx, subscriptionTransport, strings.TrimRight(provider.BaseURL, "/")+"/chat/completions", key, map[string]any{"model": m, "messages": personaMessages(ctx, v), "stream": true}, false, emit)
	}
}

func (s *core) registerStreamChat(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/chat/stream", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var q question
		if !decode(w, r, &q) {
			return
		}
		if !s.validProvider(q.Provider) || !textOK(q.Model, 128) || !textOK(q.Text, 2000) || (q.Provider == "mock" && q.Model != "mock") || (q.SessionID != "" && !mediaIDOK(q.SessionID)) {
			fail(w, 400, "invalid_request", "Specify an explicit provider, model and text")
			return
		}
		if p, ok := s.providers[q.Provider]; ok {
			if _, e := p.selectModel(q.Model); e != nil {
				fail(w, 400, "model_unavailable", "Model is not configured")
				return
			}
		}
		s.work(w, r, func(ctx context.Context) {
			if q.Provider == "chatgpt" && !connected() {
				fail(w, 409, "auth_required", "Connect the ChatGPT profile first")
				return
			}
			if q.Provider == "gemini" && !geminiReady() {
				fail(w, 409, "auth_required", "Save a Gemini API key first")
				return
			}
			started := false
			send := func(kind string, data map[string]string) error {
				if e := ctx.Err(); e != nil {
					return e
				}
				if !started {
					w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
					w.Header().Set("Cache-Control", "no-store")
					w.Header().Set("X-Accel-Buffering", "no")
					started = true
				}
				b, _ := json.Marshal(data)
				if _, e := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, b); e != nil {
					return e
				}
				return http.NewResponseController(w).Flush()
			}
			ask := func(ctx context.Context, p, m string, v []message) (string, error) {
				return s.streamAnswer(ctx, p, m, v, func(d string) error { return send("delta", map[string]string{"text": d}) })
			}
			start := time.Now()
			var e error
			if q.SessionID != "" {
				_, e = s.sessions.turn(ctx, "admin", q.SessionID, q.Provider, q.Model, q.Text, ask)
			} else {
				_, e = ask(ctx, q.Provider, q.Model, []message{{"user", q.Text}})
			}
			s.events.record("model", eventResult(ctx, e), time.Since(start), "", q.Provider, "")
			if e != nil {
				if r.Context().Err() != nil {
					return
				}
				if !started {
					if isSessionError(e) {
						sessionFailure(w, e)
						return
					}
					status, code, message := providerPublic(e)
					fail(w, status, code, message)
					return
				}
				// A server-side timeout still deserves a terminal frame when the client is connected.
				_, code, message := providerPublic(e)
				b, _ := json.Marshal(map[string]string{"code": code, "message": message})
				_, _ = fmt.Fprintf(w, "event: error\ndata: %s\n\n", b)
				_ = http.NewResponseController(w).Flush()
				return
			}
			_ = send("completed", map[string]string{"provider": q.Provider, "model": q.Model})
		})
	}))
}
