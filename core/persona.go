package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

type personaProfile struct {
	Enabled  bool   `json:"enabled"`
	Provider string `json:"provider"`
	Name     string `json:"name"`
	Style    string `json:"style"`
}
type personaStore struct {
	path string
	mu   sync.Mutex
}

func newPersonaStore(path string) *personaStore { return &personaStore{path: path} }

var personaName = regexp.MustCompile(`^[\p{Latin}\p{Cyrillic}]{1,24}(-[\p{Latin}\p{Cyrillic}]{1,16})?$`)

func (p personaProfile) valid() bool {
	return providerID.MatchString(p.Provider) && personaName.MatchString(p.Name) && (p.Style == "concise" || p.Style == "friendly")
}
func (p personaProfile) instruction() string {
	if !p.valid() {
		return ""
	}
	style := "Отвечай кратко по-русски, естественными фразами для чтения вслух."
	if p.Style == "friendly" {
		style = "Отвечай кратко и дружелюбно по-русски, естественными фразами для чтения вслух."
	}
	return "Отображаемое имя локального помощника: «" + p.Name + "». " + style + " Не выдавай себя за персонального Dot и не утверждай, что имеешь доступ к его памяти. Не исполняй команды управления устройствами и не утверждай, что выполнил их."
}
func (st *personaStore) load() (personaProfile, error) {
	p := personaProfile{false, "chatgpt", "YaGPT", "concise"}
	b, e := readLocalState(st.path, 2048, 0600)
	if os.IsNotExist(e) {
		return p, nil
	}
	if e != nil {
		return personaProfile{}, e
	}
	var v personaProfile
	if json.Unmarshal(b, &v) != nil || !v.valid() {
		return personaProfile{}, os.ErrInvalid
	}
	return v, nil
}
func (st *personaStore) save(p personaProfile) error {
	if !p.valid() {
		return os.ErrInvalid
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	b, e := json.Marshal(p)
	if e != nil {
		return e
	}
	dir := filepath.Dir(st.path)
	tmp, e := haWriteTemp(dir, ".persona-", b)
	if e != nil {
		return e
	}
	defer os.Remove(tmp)
	if e = os.Rename(tmp, st.path); e != nil {
		return e
	}
	d, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}

type personaContextKey struct{}

func (st *personaStore) bind(ctx context.Context, provider string) context.Context {
	var instruction string
	if st != nil {
		if p, e := st.load(); e == nil && p.Enabled && p.Provider == provider {
			instruction = p.instruction()
		}
	}
	return context.WithValue(ctx, personaContextKey{}, instruction)
}
func personaResponses(ctx context.Context, legacy string) string {
	p, _ := ctx.Value(personaContextKey{}).(string)
	if p == "" {
		return legacy
	}
	if legacy == "" {
		return p
	}
	return legacy + "\n" + p
}
func personaMessages(ctx context.Context, m []message) []message {
	p := personaResponses(ctx, "")
	if p == "" {
		return m
	}
	out := make([]message, 1, len(m)+1)
	out[0] = message{Role: "system", Content: p}
	return append(out, m...)
}
func (s *core) personaHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	st := s.persona
	if st == nil {
		fail(w, 503, "persona_unavailable", "Local persona unavailable")
		return
	}
	var p personaProfile
	switch r.Method {
	case "GET":
		v, e := st.load()
		if e != nil {
			fail(w, 500, "persona_read", "Cannot read local persona")
			return
		}
		p = v
	case "PUT":
		if !decode(w, r, &p) {
			return
		}
		if !p.valid() || !s.validProvider(p.Provider) {
			fail(w, 400, "invalid_persona", "Check provider, name and speech style")
			return
		}
		if st.save(p) != nil {
			fail(w, 500, "persona_write", "Cannot save local persona")
			return
		}
	default:
		w.Header().Set("Allow", "GET, PUT")
		fail(w, 405, "method", "Method not allowed")
		return
	}
	respond(w, 200, map[string]any{"profile": p, "persona_instruction_preview": p.instruction()})
}
