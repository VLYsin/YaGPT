package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type haStore struct {
	mu  sync.RWMutex
	h   *haIntegration
	dir string
}
type haPatch struct {
	URL      *string              `json:"url"`
	Token    *string              `json:"token"`
	Private  *bool                `json:"allow_private_http"`
	Entities *map[string][]string `json:"entities"`
	Aliases  *map[string]string   `json:"aliases"`
}

func (st *haStore) view() map[string]any {
	h := st.h
	entities, aliases := h.cfg.Entities, h.cfg.Aliases
	if entities == nil {
		entities = map[string][]string{}
	}
	if aliases == nil {
		aliases = map[string]string{}
	}
	tokenOK := false
	if h.status == "configured" {
		_, e := h.token()
		tokenOK = e == nil
	}
	return map[string]any{"configured": h.status == "configured", "status": h.status, "url": h.cfg.URL, "allow_private_http": h.cfg.AllowPrivateHTTP, "entities": entities, "aliases": aliases, "auth_type": "long_lived_token", "token_configured": tokenOK}
}
func haWriteTemp(dir, prefix string, data []byte) (string, error) {
	f, e := os.CreateTemp(dir, prefix)
	if e != nil {
		return "", e
	}
	name := f.Name()
	_, e = f.Write(data)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		os.Remove(name)
		return "", e
	}
	return name, nil
}
func (st *haStore) reload() {
	old := st.h
	st.h = newHA(st.dir)
	if old.client != nil {
		old.client.CloseIdleConnections()
	}
}
func (st *haStore) removeManaged(name string) {
	if strings.HasPrefix(name, "ha-managed-") && haSecretName.MatchString(name) {
		os.Remove(filepath.Join(st.h.secrets, name))
	}
}
func (st *haStore) update(p haPatch) *haProblem {
	bad := &haProblem{400, "invalid_ha_settings", "Check URL, permitted actions and aliases"}
	ioe := &haProblem{500, "ha_settings_write_failed", "Could not save Home Assistant settings"}
	cfg := st.h.cfg
	old := cfg.TokenFile
	if st.h.status == "invalid_config" {
		return &haProblem{409, "invalid_config", "Remove invalid profile explicitly before replacing it"}
	}
	if p.URL != nil {
		cfg.URL = strings.TrimRight(strings.TrimSpace(*p.URL), "/")
	}
	if p.Private != nil {
		cfg.AllowPrivateHTTP = *p.Private
	}
	if p.Entities != nil {
		cfg.Entities = *p.Entities
	}
	if p.Aliases != nil {
		cfg.Aliases = *p.Aliases
	} else if p.Entities != nil {
		a := map[string]string{}
		for k, v := range cfg.Aliases {
			if _, ok := cfg.Entities[k]; ok {
				a[k] = v
			}
		}
		cfg.Aliases = a
	}
	if cfg.URL != st.h.cfg.URL && p.Token == nil {
		return &haProblem{400, "new_token_required", "Enter a token for the new Home Assistant URL"}
	}
	if p.Token != nil {
		t := *p.Token
		if len(t) == 0 || len(t) > 8192 {
			return bad
		}
		for _, b := range []byte(t) {
			if b < 33 || b > 126 {
				return bad
			}
		}
		cfg.TokenFile = "ha-managed-placeholder"
	}
	if !validHAConfig(cfg) {
		return bad
	}
	var fresh string
	if p.Token != nil {
		if e := os.MkdirAll(st.h.secrets, 0700); e != nil {
			return ioe
		}
		var e error
		fresh, e = haWriteTemp(st.h.secrets, "ha-managed-", []byte(*p.Token))
		if e != nil {
			return ioe
		}
		cfg.TokenFile = filepath.Base(fresh)
	}
	raw, e := json.Marshal(cfg)
	if e == nil && len(raw) > 32768 {
		if fresh != "" {
			os.Remove(fresh)
		}
		return bad
	}
	if e == nil {
		var path string
		path, e = haWriteTemp(st.dir, ".ha-profile-", raw)
		if e == nil {
			e = os.Rename(path, filepath.Join(st.dir, "homeassistant.json"))
			if e != nil {
				os.Remove(path)
			}
		}
	}
	if e != nil {
		if fresh != "" {
			os.Remove(fresh)
		}
		return ioe
	}
	st.reload()
	if fresh != "" {
		st.removeManaged(old)
	}
	return nil
}
func haNormalize(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
func (s *core) registerHASettings(m *http.ServeMux, st *haStore) {
	m.HandleFunc("GET /v1/ha/settings", s.protected(func(w http.ResponseWriter, r *http.Request) {
		st.mu.RLock()
		defer st.mu.RUnlock()
		w.Header().Set("Cache-Control", "no-store")
		respond(w, 200, st.view())
	}))
	m.HandleFunc("PUT /v1/ha/settings", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var p haPatch
		if !decode(w, r, &p) {
			return
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		if e := st.update(p); e != nil {
			e.write(w)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		respond(w, 200, st.view())
	}))
	m.HandleFunc("DELETE /v1/ha/settings", s.protected(func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		defer st.mu.Unlock()
		old := st.h.cfg.TokenFile
		e := os.Remove(filepath.Join(st.dir, "homeassistant.json"))
		if e != nil && !os.IsNotExist(e) {
			fail(w, 500, "ha_settings_write_failed", "Could not remove profile")
			return
		}
		st.reload()
		st.removeManaged(old)
		w.WriteHeader(204)
	}))
	m.HandleFunc("POST /v1/ha/resolve", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Name   string `json:"name"`
			Action string `json:"action"`
		}
		if !decode(w, r, &q) {
			return
		}
		st.mu.RLock()
		defer st.mu.RUnlock()
		h := st.h
		if h.status != "configured" {
			fail(w, 409, h.status, "Configure Home Assistant first")
			return
		}
		name := haNormalize(q.Name)
		if name == "" || len(name) > 160 || q.Action == "" {
			fail(w, 400, "invalid_action", "Specify an exact name and action")
			return
		}
		id := ""
		for entity := range h.cfg.Entities {
			if entity == name || haNormalize(h.cfg.Aliases[entity]) == name {
				if id != "" {
					fail(w, 409, "ha_ambiguous_name", "Specify the exact entity ID")
					return
				}
				id = entity
			}
		}
		if id == "" {
			fail(w, 404, "ha_not_found", "No allowed entity with that name")
			return
		}
		if !haContains(h.cfg.Entities[id], q.Action) {
			fail(w, 403, "ha_action_not_allowed", "Action is not enabled for this entity")
			return
		}
		respond(w, 200, map[string]any{"entity_id": id, "action": q.Action, "preview": true})
	}))
}
