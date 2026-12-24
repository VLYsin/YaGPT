package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

const (
	historyPairs        = 8
	historyBytes        = 32768
	historyMessageBytes = 8192
	historyCapacity     = 32
	sessionTTL          = 30 * time.Minute
)

var (
	errSessionDisabled = errors.New("session history disabled")
	errSessionMissing  = errors.New("session unavailable for this device or provider")
	errSessionBusy     = errors.New("session already processing a turn")
	errSessionFull     = errors.New("session capacity reached")
	errMessages        = errors.New("invalid or oversized conversation")
	ownerPattern       = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
)

func validateMessages(v []message) error {
	if len(v) == 0 || len(v) > 2*historyPairs+1 || len(v)%2 != 1 {
		return errMessages
	}
	n := 0
	for i, m := range v {
		r := "user"
		if i%2 == 1 {
			r = "assistant"
		}
		n += len(m.Content)
		if m.Role != r || !utf8.ValidString(m.Content) || strings.TrimSpace(m.Content) == "" || len(m.Content) > historyMessageBytes || n > historyBytes {
			return errMessages
		}
	}
	return nil
}
func (s *core) askWithHistory(ctx context.Context, p, model string, v []message) (string, error) {
	ctx = s.persona.bind(ctx, p)
	if e := validateMessages(v); e != nil {
		return "", e
	}
	if a, ok := s.providers[p]; ok {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.Proxy = nil
		defer tr.CloseIdleConnections()
		return a.askMessages(ctx, tr, model, v)
	}
	switch p {
	case "mock":
		return s.chat(ctx, p, model, v[len(v)-1].Content)
	case "chatgpt":
		profile, e := freshAccess(ctx, dataDir+"/oauth")
		if e != nil {
			return "", e
		}
		profile.Model = model
		return askChatTransportWithHistory(ctx, subscriptionTransport, profile, v)
	case "gemini":
		return geminiAsk(ctx, model, v)
	}
	return "", errSessionMissing
}

type sessionInfo struct {
	ID       string    `json:"id"`
	Owner    string    `json:"owner"`
	Provider string    `json:"provider"`
	Model    string    `json:"model"`
	Turns    int       `json:"turns"`
	Expires  time.Time `json:"expires_at"`
}
type conversation struct {
	sessionInfo
	dialogUntil time.Time
	messages    []message
	cancel      context.CancelFunc
	timer       *time.Timer
}
type sessionStore struct {
	mu      sync.Mutex
	enabled bool
	grants  map[string]dialogGrant
	items   map[string]*conversation
}

func (st *sessionStore) removeLocked(c *conversation) {
	delete(st.items, c.ID)
	if c.timer != nil {
		c.timer.Stop()
	}
	if c.cancel != nil {
		c.cancel()
	}
	c.messages = nil
}
func (st *sessionStore) armLocked(c *conversation) {
	if c.timer != nil {
		c.timer.Stop()
	}
	exp := time.Now().Add(sessionTTL)
	if !c.dialogUntil.IsZero() && c.dialogUntil.Before(exp) {
		exp = c.dialogUntil
	}
	c.Expires = exp
	c.timer = time.AfterFunc(time.Until(exp), func() {
		st.mu.Lock()
		defer st.mu.Unlock()
		if st.items[c.ID] == c && c.Expires.Equal(exp) {
			st.removeLocked(c)
		}
	})
}
func (st *sessionStore) clearLocked() {
	st.grants = nil
	for _, c := range st.items {
		st.removeLocked(c)
	}
}
func (st *sessionStore) create(owner, p, m string) (sessionInfo, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.createLocked(owner, p, m, time.Time{})
}
func (st *sessionStore) createLocked(owner, p, m string, deadline time.Time) (sessionInfo, error) {
	if !st.enabled {
		return sessionInfo{}, errSessionDisabled
	}
	if len(st.items) >= historyCapacity {
		return sessionInfo{}, errSessionFull
	}
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		return sessionInfo{}, e
	}
	if st.items == nil {
		st.items = make(map[string]*conversation)
	}
	c := &conversation{dialogUntil: deadline, sessionInfo: sessionInfo{ID: hex.EncodeToString(b[:]), Owner: owner, Provider: p, Model: m}}
	st.items[c.ID] = c
	st.armLocked(c)
	return c.sessionInfo, nil
}
func trimMessages(v []message, maxLen, maxBytes int) []message {
	n := 0
	for _, m := range v {
		n += len(m.Content)
	}
	for len(v) >= 2 && (len(v) > maxLen || n > maxBytes) {
		n -= len(v[0].Content) + len(v[1].Content)
		v = v[2:]
	}
	return append([]message(nil), v...)
}
func (st *sessionStore) turn(ctx context.Context, owner, id, p, m, q string, ask func(context.Context, string, string, []message) (string, error)) (string, error) {
	if e := validateMessages([]message{{"user", q}}); e != nil {
		return "", e
	}
	st.mu.Lock()
	if !st.enabled {
		st.mu.Unlock()
		return "", errSessionDisabled
	}
	c := st.items[id]
	if c == nil || c.Owner != owner || c.Provider != p || c.Model != m || !time.Now().Before(c.Expires) {
		st.mu.Unlock()
		return "", errSessionMissing
	}
	if c.cancel != nil {
		st.mu.Unlock()
		return "", errSessionBusy
	}
	ctx, cancel := context.WithCancel(ctx)
	c.cancel = cancel
	defer cancel()
	v := append(append([]message(nil), c.messages...), message{"user", q})
	v = trimMessages(v, 2*historyPairs+1, historyBytes)
	st.mu.Unlock()
	result, e := ask(ctx, p, m, v)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.items[id] != c || !time.Now().Before(c.Expires) {
		return "", errSessionMissing
	}
	c.cancel = nil
	if e != nil {
		return "", e
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	// Do not truncate provider text into a different meaning. Oversized pairs are not retained.
	if len(result) <= historyMessageBytes && utf8.ValidString(result) && strings.TrimSpace(result) != "" {
		c.messages = trimMessages(append(v, message{"assistant", result}), 2*historyPairs, historyBytes)
		c.Turns = len(c.messages) / 2
	} else {
		c.messages = nil
		c.Turns = 0
	}
	st.armLocked(c)
	return result, nil
}
func (s *core) answerSession(ctx context.Context, owner, id, p, m, q string) (string, error) {
	if id == "" {
		return s.ask(ctx, p, m, q)
	}
	return s.sessions.turn(ctx, owner, id, p, m, q, s.askWithHistory)
}
func sessionFailure(w http.ResponseWriter, e error) {
	status, code := 400, "invalid_session"
	switch e {
	case errSessionDisabled:
		status, code = 409, "history_disabled"
	case errSessionBusy:
		status, code = 409, "session_busy"
	case errSessionMissing:
		status, code = 404, "session_unavailable"
	case errSessionFull:
		status, code = 429, "session_capacity"
	}
	fail(w, status, code, e.Error())
}
func (s *core) registerSessions(mux *http.ServeMux) {
	st := &s.sessions
	route := func(path string, h http.HandlerFunc) {
		mux.HandleFunc(path, s.protected(func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Cache-Control", "no-store"); h(w, r) }))
	}
	settings := func() map[string]any {
		return map[string]any{"enabled": st.enabled, "persistent": false, "retention_seconds": int(sessionTTL.Seconds()), "max_sessions": historyCapacity, "max_turns": historyPairs, "max_context_bytes": historyBytes}
	}
	route("GET /v1/sessions/settings", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		out := settings()
		st.mu.Unlock()
		respond(w, 200, out)
	})
	route("PUT /v1/sessions/settings", func(w http.ResponseWriter, r *http.Request) {
		var v struct {
			Enabled *bool `json:"enabled"`
		}
		if !decode(w, r, &v) {
			return
		}
		if v.Enabled == nil {
			fail(w, 400, "missing_enabled", "Explicit enabled value required")
			return
		}
		st.mu.Lock()
		st.enabled = *v.Enabled
		if !st.enabled {
			st.clearLocked()
		}
		out := settings()
		st.mu.Unlock()
		respond(w, 200, out)
	})
	route("POST /v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		var v struct {
			Owner    string `json:"owner"`
			Provider string `json:"provider"`
			Model    string `json:"model"`
		}
		if !decode(w, r, &v) {
			return
		}
		if !ownerPattern.MatchString(v.Owner) || !s.validProvider(v.Provider) || !textOK(v.Model, 128) || v.Provider == "mock" && v.Model != "mock" {
			fail(w, 400, "invalid_binding", "Explicit owner, provider and model required")
			return
		}
		if a, ok := s.providers[v.Provider]; ok {
			if _, e := a.selectModel(v.Model); e != nil {
				fail(w, 400, "invalid_model", "Model not configured")
				return
			}
		}
		out, e := st.create(v.Owner, v.Provider, v.Model)
		if e != nil {
			sessionFailure(w, e)
			return
		}
		respond(w, 201, out)
	})
	route("GET /v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		out := []sessionInfo{}
		for _, c := range st.items {
			out = append(out, c.sessionInfo)
		}
		st.mu.Unlock()
		sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
		respond(w, 200, map[string]any{"sessions": out})
	})
	route("DELETE /v1/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		c := st.items[r.PathValue("id")]
		if c != nil {
			st.removeLocked(c)
		}
		st.mu.Unlock()
		if c == nil {
			sessionFailure(w, errSessionMissing)
			return
		}
		w.WriteHeader(204)
	})
	route("DELETE /v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		st.clearLocked()
		st.mu.Unlock()
		w.WriteHeader(204)
	})
}

func isSessionError(e error) bool {
	return errors.Is(e, errSessionDisabled) || errors.Is(e, errSessionMissing) || errors.Is(e, errSessionBusy) || errors.Is(e, errSessionFull) || errors.Is(e, errMessages)
}
