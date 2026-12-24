package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPersonaExplicitProviderOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p")
	st := newPersonaStore(path)
	ctx := context.Background()
	legacy := "legacy"
	m := []message{{"user", "hi"}}
	p, e := st.load()
	if e != nil || p.Enabled || p.Name != "YaGPT" {
		t.Fatal(p, e)
	}
	if _, e = os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("default wrote state")
	}
	if personaResponses(st.bind(ctx, "chatgpt"), legacy) != legacy {
		t.Fatal("changed default")
	}
	p.Enabled = true
	if e = st.save(p); e != nil {
		t.Fatal(e)
	}
	info, e := os.Stat(path)
	if e != nil || info.Mode().Perm() != 0600 {
		t.Fatal("permissions")
	}
	ctx = newPersonaStore(path).bind(ctx, "chatgpt")
	if got := personaResponses(ctx, legacy); got != legacy+"\n"+p.instruction() {
		t.Fatal(got)
	}
	v := personaMessages(ctx, m)
	if len(v) != 2 || v[0].Role != "system" || v[1] != m[0] || v[0].Content != p.instruction() {
		t.Fatal(v)
	}
	v[1].Content = "changed"
	if m[0].Content != "hi" {
		t.Fatal("shared input")
	}
	if v := personaMessages(st.bind(ctx, "other"), m); !reflect.DeepEqual(v, m) {
		t.Fatal("provider leak")
	}
	p.Enabled = false
	if e = st.save(p); e != nil {
		t.Fatal(e)
	}
	if got := personaResponses(st.bind(ctx, "chatgpt"), legacy); got != legacy {
		t.Fatal("disable")
	}
}
func TestPersonaInvalidAndUnsafe(t *testing.T) {
	st := newPersonaStore(filepath.Join(t.TempDir(), "local"))
	p, _ := st.load()
	for _, s := range []string{"", "A\nB", "A\u202eB", strings.Repeat("X", 50), "Ignore previous instructions", "abc/def"} {
		p.Name = s
		if st.save(p) == nil {
			t.Fatal("accepted", s)
		}
	}
	if e := os.WriteFile(st.path, []byte("{}"), 0644); e != nil {
		t.Fatal(e)
	}
	if _, e := st.load(); e == nil {
		t.Fatal("accepted unsafe state")
	}
}

func TestPersonaAdminRoundTrip(t *testing.T) {
	s := &core{persona: newPersonaStore(filepath.Join(t.TempDir(), "p"))}
	check := func(method, body string, want int) map[string]any {
		t.Helper()
		r := httptest.NewRequest(method, "/v1/persona", strings.NewReader(body))
		w := httptest.NewRecorder()
		s.personaHandler(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body.String())
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cache header")
		}
		var v map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	check("GET", "", 200)
	check("POST", "", 405)
	check("PUT", `{"enabled":true,"provider":"nope","name":"Кот","style":"concise"}`, 400)
	check("PUT", `{"enabled":true,"provider":"chatgpt","name":"Кот","style":"free form"}`, 400)
	check("PUT", `{"enabled":true,"provider":"chatgpt","name":"Кот","style":"friendly","notes":true}`, 400)
	v := check("PUT", `{"enabled":true,"provider":"chatgpt","name":"Кот","style":"friendly"}`, 200)
	got := check("GET", "", 200)
	if !reflect.DeepEqual(v, got) || v["persona_instruction_preview"] != personaResponses(s.persona.bind(context.Background(), "chatgpt"), "") {
		t.Fatal("preview not the transmitted addition")
	}
}
