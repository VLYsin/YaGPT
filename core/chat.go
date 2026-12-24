package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

type chatProfile struct {
	AccessToken string    `json:"access_token"`
	ExpiresAt   time.Time `json:"expires_at"`
	Model       string    `json:"model"`
}

func loadChatProfile(path string) (chatProfile, error) {
	var p chatProfile
	bad := errors.New("профиль ChatGPT недоступен: нужен файл владельца с режимом 0600")
	fd, e := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if e != nil {
		return p, bad
	}
	f := os.NewFile(uintptr(fd), "ChatGPT profile")
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || st.Size() > 32768 {
		return p, bad
	}
	b, e := io.ReadAll(io.LimitReader(f, 32769))
	if e != nil || len(b) > 32768 || json.Unmarshal(b, &p) != nil {
		return chatProfile{}, errors.New("неверный формат профиля ChatGPT")
	}
	if !p.ExpiresAt.After(time.Now().Add(30 * time.Second)) {
		return chatProfile{}, errors.New("срок входа ChatGPT истёк или не указан; обновите официальный профиль")
	}
	if p.AccessToken == "" || len(p.AccessToken) > 16384 || strings.HasPrefix(p.AccessToken, "sk-") {
		return chatProfile{}, errors.New("нужен OAuth-токен проекта Sign in with ChatGPT")
	}
	for _, c := range p.AccessToken {
		if c <= 32 || c >= 127 {
			return chatProfile{}, errors.New("неверный формат OAuth-токена")
		}
	}
	return p, nil
}

func askChat(ctx context.Context, profilePath, question string) (string, error) {
	p, e := loadChatProfile(profilePath)
	if e != nil {
		return "", e
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	defer tr.CloseIdleConnections()
	return askChatTransport(ctx, tr, p, question)
}

var safeCodePattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,100}$`)

func safeCode(s string) string {
	if !safeCodePattern.MatchString(s) {
		return "unknown"
	}
	return s
}
func askChatTransport(ctx context.Context, tr http.RoundTripper, p chatProfile, question string) (string, error) {
	question = strings.TrimSpace(question)
	if question == "" || len(question) > 8192 || !utf8.ValidString(question) {
		return "", errors.New("пустой, слишком длинный или некорректный вопрос")
	}
	return askChatTransportWithHistory(ctx, tr, p, []message{{"user", question}})
}

func askChatTransportWithHistory(ctx context.Context, tr http.RoundTripper, p chatProfile, messages []message) (string, error) {
	if e := validateMessages(messages); e != nil {
		return "", e
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	answer, e := streamSubscription(ctx, tr, p, p.Model, messages, func(string) error { return nil })
	return strings.TrimSpace(answer), e
}

// parseModelCatalog accepts only visible models from the subscription catalog.
func parseModelCatalog(r io.Reader) ([]string, error) {
	const limit = 4 << 20
	raw, e := io.ReadAll(io.LimitReader(r, limit+1))
	var catalog struct {
		Models []struct {
			Slug       string
			Visibility string
		}
	}
	if e != nil || len(raw) > limit || json.Unmarshal(raw, &catalog) != nil || catalog.Models == nil {
		return nil, errors.New("invalid model catalog")
	}
	out := []string{}
	seen := map[string]bool{}
	for _, m := range catalog.Models {
		if m.Visibility == "list" && m.Slug != "" && len(m.Slug) <= 128 && !seen[m.Slug] {
			out = append(out, m.Slug)
			seen[m.Slug] = true
		}
	}
	return out, nil
}
func fetchSubscriptionModels(ctx context.Context, tr http.RoundTripper, token string) ([]string, error) {
	req, e := http.NewRequestWithContext(ctx, "GET", "https://api.openai.com/v1/models", nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("Authorization", "Bearer "+token)
	c := &http.Client{Transport: tr, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := c.Do(req)
	if e != nil {
		return nil, providerNetworkFailure(ctx, e, "catalog")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, httpProviderFailure(res, "catalog")
	}
	models, e := parseModelCatalog(res.Body)
	if e != nil {
		return nil, failure("catalog_invalid", "Провайдер не вернул ожидаемый каталог моделей.", "catalog", 502)
	}
	return models, nil
}

// Require a terminal completed OpenAI response. Never interpret HTML or arbitrary
// intermediary data as a model response; the body is not logged.
func readChatResponse(contentType string, r io.Reader) (string, error) {
	typ, _, e := mime.ParseMediaType(contentType)
	b := bufio.NewReader(r)
	if e == nil && typ == "text/event-stream" {
		return readChatStream(b)
	}
	if e == nil && typ == "application/json" {
		raw, e := io.ReadAll(io.LimitReader(b, (4<<20)+1))
		if e != nil || len(raw) > 4<<20 {
			return "", errors.New("invalid JSON response size")
		}
		var response struct {
			Object string
			Status string
			Error  struct {
				Code string
				Type string
			}
			IncompleteDetails struct{ Reason string } `json:"incomplete_details"`
			Output            []struct {
				Type    string
				Role    string
				Content []struct {
					Type string
					Text string
				}
			}
		}
		if json.Unmarshal(raw, &response) != nil {
			return "", errors.New("OpenAI returned malformed JSON instead of stream")
		}
		if response.Error.Code != "" || response.Error.Type != "" {
			return "", fmt.Errorf("OpenAI JSON code=%s type=%s", safeCode(response.Error.Code), safeCode(response.Error.Type))
		}
		if response.Object != "response" || response.Status != "completed" {
			return "", fmt.Errorf("unexpected JSON response: object=%s status=%s reason=%s", safeCode(response.Object), safeCode(response.Status), safeCode(response.IncompleteDetails.Reason))
		}
		var out strings.Builder
		for _, o := range response.Output {
			if o.Type != "message" || o.Role != "assistant" {
				continue
			}
			for _, c := range o.Content {
				if c.Type == "output_text" {
					if out.Len()+len(c.Text) > 16384 {
						return "", errors.New("OpenAI reply too long")
					}
					out.WriteString(c.Text)
				}
			}
		}
		if t := strings.TrimSpace(out.String()); t != "" {
			return t, nil
		}
		return "", errors.New("completed JSON response has no text")
	}
	// Some gateways omit or alter the header. Only an unmistakable SSE event can
	// enter the parser, which still requires response.completed.
	prefix, _ := b.Peek(32)
	trimmed := strings.TrimSpace(string(prefix))
	if strings.HasPrefix(trimmed, "data:") || strings.HasPrefix(trimmed, "event:") {
		return readChatStream(b)
	}
	if typ == "" {
		typ = "missing-or-invalid"
	}
	if len(typ) > 100 || strings.ContainsAny(typ, string([]byte{13, 10, 9})) {
		typ = "invalid"
	}
	return "", fmt.Errorf("unexpected OpenAI content type=%s; no completed response", typ)
}

func readChatStream(r io.Reader) (string, error) {
	s := bufio.NewScanner(io.LimitReader(r, 4<<20))
	s.Buffer(make([]byte, 4096), 256<<10)
	var data, out strings.Builder
	for s.Scan() {
		line := s.Text()
		if strings.HasPrefix(line, "data:") {
			if data.Len()+len(line) > 256<<10 {
				break
			}
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(line[5:], " "))
			continue
		}
		if line != "" || data.Len() == 0 {
			continue
		}
		var event struct {
			Type     string
			Delta    string
			Code     string
			Error    struct{ Code string }
			Response struct {
				Error             struct{ Code string }
				IncompleteDetails struct {
					Reason string `json:"reason"`
				} `json:"incomplete_details"`
			}
		}
		if json.Unmarshal([]byte(data.String()), &event) != nil {
			break
		}
		data.Reset()
		switch event.Type {
		case "error", "response.failed", "response.incomplete":
			code := event.Response.Error.Code
			if code == "" {
				code = event.Error.Code
			}
			if code == "" {
				code = event.Code
			}
			if code == "" {
				code = event.Response.IncompleteDetails.Reason
			}
			return "", fmt.Errorf("%s code=%s", safeCode(event.Type), safeCode(code))
		case "response.output_text.delta":
			if out.Len()+len(event.Delta) > 16384 {
				return "", errors.New("ответ ChatGPT слишком длинный")
			}
			out.WriteString(event.Delta)
		case "response.completed":
			if t := strings.TrimSpace(out.String()); t != "" {
				return t, nil
			}
			return "", errors.New("ChatGPT не вернул текст")
		}
	}
	return "", errors.New("поток ChatGPT оборвался до завершения")
}
