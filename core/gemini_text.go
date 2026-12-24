package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

var geminiModelSlug = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func geminiDefaultTextModel() string {
	if v := strings.TrimSpace(os.Getenv("YAGPT_GEMINI_TEXT_MODEL")); v != "" {
		return v
	}
	return savedModelFile(filepath.Join(dataDir, "gemini-text-model"), "gemini-3.5-flash-lite")
}

func geminiBaseURL() string {
	return strings.TrimRight(envOr("YAGPT_GEMINI_API_URL", "https://generativelanguage.googleapis.com/v1beta"), "/")
}

func geminiTextKey() (string, error) {
	return newGeminiVoice().loadKey()
}

func geminiReady() bool {
	_, e := geminiTextKey()
	return e == nil
}

func geminiModels(ctx context.Context) ([]string, error) {
	key, e := geminiTextKey()
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	u := geminiBaseURL() + "/models?key=" + url.QueryEscape(key)
	req, e := http.NewRequestWithContext(ctx, "GET", u, nil)
	if e != nil {
		return nil, e
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		return nil, errors.New("gemini models request failed")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, errors.New("gemini models unavailable")
	}
	raw, e := readLimited(res.Body, 2<<20)
	if e != nil {
		return nil, errors.New("invalid gemini models response")
	}
	var v struct {
		Models []struct {
			Name                       string   `json:"name"`
			SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
		} `json:"models"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return nil, errors.New("invalid gemini models response")
	}
	out := make([]string, 0, len(v.Models))
	seen := map[string]bool{}
	for _, m := range v.Models {
		ok := false
		for _, method := range m.SupportedGenerationMethods {
			if method == "generateContent" {
				ok = true
				break
			}
		}
		if !ok {
			continue
		}
		slug := strings.TrimPrefix(m.Name, "models/")
		if !geminiModelSlug.MatchString(slug) || seen[slug] {
			continue
		}
		seen[slug] = true
		out = append(out, slug)
		if len(out) >= 100 {
			break
		}
	}
	sort.Strings(out)
	if len(out) == 0 {
		return nil, errors.New("no gemini text models available")
	}
	def := geminiDefaultTextModel()
	for i, m := range out {
		if m == def {
			out = append([]string{def}, append(append([]string(nil), out[:i]...), out[i+1:]...)...)
			break
		}
	}
	return out, nil
}

func geminiAsk(ctx context.Context, model string, messages []message) (string, error) {
	var systemParts []string
	conversation := make([]message, 0, len(messages))
	for _, m := range messages {
		if m.Role == "system" {
			if strings.TrimSpace(m.Content) == "" || len(m.Content) > historyMessageBytes || !utf8.ValidString(m.Content) {
				return "", errMessages
			}
			systemParts = append(systemParts, m.Content)
			continue
		}
		conversation = append(conversation, m)
	}
	if e := validateMessages(conversation); e != nil {
		return "", e
	}
	key, e := geminiTextKey()
	if e != nil {
		return "", errGeminiNotConfigured
	}
	model = strings.TrimPrefix(strings.TrimSpace(model), "models/")
	if model == "" {
		model = geminiDefaultTextModel()
	}
	if !geminiModelSlug.MatchString(model) {
		return "", errors.New("invalid gemini model")
	}
	var system strings.Builder
	system.WriteString(strings.Join(systemParts, "\n"))
	contents := make([]map[string]any, 0, len(conversation))
	for _, m := range conversation {
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		contents = append(contents, map[string]any{"role": role, "parts": []map[string]any{{"text": m.Content}}})
	}
	if len(contents) == 0 {
		return "", errors.New("empty gemini contents")
	}
	payload := map[string]any{"contents": contents}
	if system.Len() > 0 {
		payload["systemInstruction"] = map[string]any{"parts": []map[string]any{{"text": system.String()}}}
	}
	body, e := json.Marshal(payload)
	if e != nil {
		return "", e
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	u := geminiBaseURL() + "/models/" + url.PathEscape(model) + ":generateContent?key=" + url.QueryEscape(key)
	req, e := http.NewRequestWithContext(ctx, "POST", u, bytes.NewReader(body))
	if e != nil {
		return "", e
	}
	req.Header.Set("Content-Type", "application/json")
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("gemini request failed")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", errors.New("gemini provider request failed")
	}
	raw, e := readLimited(res.Body, 1<<20)
	if e != nil {
		return "", errors.New("invalid gemini response")
	}
	var resp struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
	}
	if json.Unmarshal(raw, &resp) != nil || len(resp.Candidates) == 0 {
		return "", errors.New("empty gemini response")
	}
	var text strings.Builder
	for _, p := range resp.Candidates[0].Content.Parts {
		text.WriteString(p.Text)
	}
	answer := strings.TrimSpace(text.String())
	if answer == "" {
		return "", errors.New("empty gemini response")
	}
	return truncateRunes(answer, 32768), nil
}
