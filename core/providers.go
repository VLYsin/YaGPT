package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

type compatibleProvider struct {
	ID      string   `json:"id"`
	BaseURL string   `json:"base_url"`
	KeyFile string   `json:"key_file,omitempty"`
	Models  []string `json:"models"`
}

var providerID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

func loadProviders(path string) (map[string]compatibleProvider, error) {
	out := map[string]compatibleProvider{}
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(e) {
		return out, nil
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() > 32768 {
		return nil, errors.New("invalid provider config file")
	}
	return parseProviderConfig(f)
}
func parseProviderConfig(f io.Reader) (map[string]compatibleProvider, error) {
	out := map[string]compatibleProvider{}
	b, e := readLimited(f, 32768)
	var v []compatibleProvider
	if e != nil || json.Unmarshal(b, &v) != nil || len(v) > 20 {
		return nil, errors.New("invalid providers configuration")
	}
	for _, p := range v {
		u, e := url.Parse(p.BaseURL)
		if !providerID.MatchString(p.ID) || providerOK(p.ID) || out[p.ID].ID != "" || e != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || (u.Scheme != "https" && !(u.Scheme == "http" && p.KeyFile == "")) || len(p.Models) == 0 || len(p.Models) > 100 {
			return nil, errors.New("invalid provider entry")
		}
		if p.KeyFile != "" && (!strings.HasPrefix(p.KeyFile, "/state/secrets/") || filepath.Clean(p.KeyFile) != p.KeyFile) {
			return nil, errors.New("invalid provider key file")
		}
		seen := map[string]bool{}
		for _, m := range p.Models {
			if !textOK(m, 128) || seen[m] {
				return nil, errors.New("invalid model entry")
			}
			seen[m] = true
		}
		out[p.ID] = p
	}
	return out, nil
}
func (p compatibleProvider) selectModel(model string) (string, error) {
	if model == "" {
		return p.Models[0], nil
	}
	for _, m := range p.Models {
		if m == model {
			return m, nil
		}
	}
	return "", errors.New("model not configured")
}
func (p compatibleProvider) key() (string, error) {
	if p.KeyFile == "" {
		return "", nil
	}
	if managedEntry(p) && !safeManagedKeyPresent(p.ID) {
		return "", errors.New("unsafe managed key file")
	}
	f, e := os.OpenFile(p.KeyFile, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return "", e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 {
		return "", errors.New("unsafe key file")
	}
	raw, e := readLimited(f, 8192)
	key := strings.TrimSpace(string(raw))
	if e != nil || key == "" || strings.ContainsAny(key, "\r\n") {
		return "", errors.New("invalid key file")
	}
	return key, nil
}
func (p compatibleProvider) ask(ctx context.Context, tr http.RoundTripper, model, question string) (string, error) {
	return p.askMessages(ctx, tr, model, []message{{"user", question}})
}
func (p compatibleProvider) askMessages(ctx context.Context, tr http.RoundTripper, model string, messages []message) (string, error) {
	if e := validateMessages(messages); e != nil {
		return "", e
	}
	model, e := p.selectModel(model)
	if e != nil {
		return "", e
	}
	key, e := p.key()
	if e != nil {
		return "", e
	}
	body, _ := json.Marshal(map[string]any{"model": model, "messages": personaMessages(ctx, messages), "stream": false})
	req, e := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(p.BaseURL, "/")+"/chat/completions", bytes.NewReader(body))
	if e != nil {
		return "", e
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := &http.Client{Transport: tr, Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		return "", e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", errors.New("provider request failed")
	}
	raw, e := readLimited(res.Body, 1<<20)
	var response struct {
		Choices []struct {
			Message      struct{ Content string }
			FinishReason string `json:"finish_reason"`
		}
	}
	if e != nil || json.Unmarshal(raw, &response) != nil || len(response.Choices) == 0 || strings.TrimSpace(response.Choices[0].Message.Content) == "" || response.Choices[0].FinishReason != "stop" {
		return "", errors.New("incomplete provider response")
	}
	return response.Choices[0].Message.Content, nil
}
func (s *core) validProvider(p string) bool { _, ok := s.providers[p]; return providerOK(p) || ok }
func (s *core) ask(ctx context.Context, p, model, text string) (string, error) {
	ctx = s.persona.bind(ctx, p)
	if v, ok := s.providers[p]; ok {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.Proxy = nil
		defer tr.CloseIdleConnections()
		return v.ask(ctx, tr, model, text)
	}
	return s.chat(ctx, p, model, text)
}
func (s *core) listProviders() []map[string]any {
	result := []map[string]any{{"id": "mock", "available": true, "models": []string{"mock"}}, {"id": "chatgpt", "available": connected(), "authorization": "Sign in with ChatGPT", "models": []string{}, "note": "Use GET /v1/models?provider=chatgpt after sign-in."}, {"id": "gemini", "available": geminiReady(), "authorization": "Google AI Studio API key (server)", "models": []string{}, "note": "Use GET /v1/models?provider=gemini after saving the key in Voice → Gemini Live."}}
	for _, p := range s.providers {
		_, e := p.key()
		result = append(result, map[string]any{"id": p.ID, "available": e == nil, "authorization": "OpenAI-compatible", "models": p.Models, "note": "Configured models; connectivity is not checked until requested."})
	}
	return result
}
