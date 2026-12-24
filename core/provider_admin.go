package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
)

// Only exact compiled origins are configurable from the web. Other providers
// remain the operator's file-only responsibility. No browser-supplied URL,
// secret value, key path, probe, redirect or subscription OAuth is accepted.
var managedProviderOrigins = map[string]string{
	"deepseek":   "https://api.deepseek.com/v1",
	"openai-api": "https://api.openai.com/v1",
	"mistral":    "https://api.mistral.ai/v1",
}
var managedModelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,95}$`)

type providerEditor struct {
	mu   sync.Mutex
	path string
	s    *core
}

func managedKeyPath(id string) string { return "/state/secrets/provider-" + id + ".key" }
func managedEntry(p compatibleProvider) bool {
	return managedProviderOrigins[p.ID] != "" && p.BaseURL == managedProviderOrigins[p.ID] && p.KeyFile == managedKeyPath(p.ID)
}
func acceptableManagedModels(ms []string) bool {
	if len(ms) < 1 || len(ms) > 64 {
		return false
	}
	seen := map[string]bool{}
	for _, m := range ms {
		if !managedModelPattern.MatchString(m) || strings.Contains(m, "..") || seen[m] {
			return false
		}
		seen[m] = true
	}
	return true
}
func readProviderConfigForEditor(path string) (map[string]compatibleProvider, error) {
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(e) {
		return map[string]compatibleProvider{}, nil
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	fi, e := f.Stat()
	if e != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0022 != 0 || fi.Size() > 32768 {
		return nil, errors.New("unsafe provider file")
	}
	raw, e := readLimited(f, 32768)
	if e != nil {
		return nil, e
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var rows []compatibleProvider
	if d.Decode(&rows) != nil {
		return nil, errors.New("unsupported provider schema")
	}
	// Validate the same opened inode with the authoritative Linux backend parser.
	return parseProviderConfig(bytes.NewReader(raw))
}
func sameProviderEntry(a, b compatibleProvider) bool {
	return a.ID == b.ID && a.BaseURL == b.BaseURL && a.KeyFile == b.KeyFile && slices.Equal(a.Models, b.Models)
}
func (e *providerEditor) persist(rows map[string]compatibleProvider) error {
	ids := make([]string, 0, len(rows))
	for k := range rows {
		ids = append(ids, k)
	}
	sort.Strings(ids)
	v := make([]compatibleProvider, 0, len(ids))
	for _, id := range ids {
		v = append(v, rows[id])
	}
	b, err := json.Marshal(v)
	if err != nil || len(b) > 32768 || len(v) > 20 {
		return errors.New("provider limit")
	}
	dir := filepath.Dir(e.path)
	f, err := os.CreateTemp(dir, ".providers-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err = f.Chmod(0600); err != nil {
		return err
	}
	if _, err = f.Write(b); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if _, err = loadProviders(f.Name()); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), e.path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
func safeManagedKeyPresent(id string) bool {
	path := managedKeyPath(id)
	dir, e := os.Lstat(filepath.Dir(path))
	if e != nil || !dir.IsDir() || dir.Mode().Perm()&0022 != 0 {
		return false
	}
	st, e := os.Lstat(path)
	return e == nil && st.Mode().IsRegular() && st.Mode().Perm() == 0600 && st.Size() > 0 && st.Size() <= 8192
}

// Call with primary cfgMu already held, just before writing new device settings.
// This prevents selecting a currently live catalog entry staged for removal.
func stagedProviderPermits(path, id, model string) bool {
	if providerOK(id) {
		return true
	}
	rows, err := readProviderConfigForEditor(path)
	if err != nil {
		return false
	}
	p, ok := rows[id]
	if !ok {
		return false
	}
	_, err = p.selectModel(model)
	return err == nil
}
func (s *core) registerProviderAdmin(m *http.ServeMux, path string) {
	ed := &providerEditor{path: path, s: s}
	m.HandleFunc("GET /v1/provider-settings", s.protected(func(w http.ResponseWriter, r *http.Request) {
		ed.mu.Lock()
		defer ed.mu.Unlock()
		rows, e := readProviderConfigForEditor(path)
		if e != nil {
			fail(w, 503, "provider_config", "Provider configuration unavailable")
			return
		}
		ids := []string{}
		for k := range managedProviderOrigins {
			ids = append(ids, k)
		}
		sort.Strings(ids)
		out := []map[string]any{}
		for _, id := range ids {
			stage, staged := rows[id]
			live, active := s.providers[id]
			editable := (!staged || managedEntry(stage)) && (!active || managedEntry(live))
			row := map[string]any{"id": id, "origin": managedProviderOrigins[id], "editable": editable, "configured": staged, "active": active, "restart_required": !sameProviderEntry(live, stage), "key_file_present": safeManagedKeyPresent(id)}
			if editable {
				row["models"] = stage.Models
				if stage.Models == nil {
					row["models"] = []string{}
				}
			}
			out = append(out, row)
		}
		respond(w, 200, map[string]any{"providers": out})
	}))
	mutate := func(remove bool) http.HandlerFunc {
		return s.protected(func(w http.ResponseWriter, r *http.Request) {
			id := r.PathValue("id")
			origin, ok := managedProviderOrigins[id]
			if !ok {
				fail(w, 404, "unknown_preset", "Unsupported preset")
				return
			}
			var body struct {
				Models []string `json:"models"`
			}
			if !remove && (!decode(w, r, &body)) {
				return
			}
			if !remove && !acceptableManagedModels(body.Models) {
				fail(w, 400, "invalid_models", "Use 1–64 unique model IDs")
				return
			}
			ed.mu.Lock()
			defer ed.mu.Unlock()
			if s.device != nil {
				s.device.cfgMu.Lock()
				defer s.device.cfgMu.Unlock()
			}
			rows, e := readProviderConfigForEditor(path)
			if e != nil {
				fail(w, 503, "provider_config", "Provider configuration unavailable")
				return
			}
			if row, ok := rows[id]; ok && !managedEntry(row) {
				fail(w, 409, "file_managed", "Existing provider is file-managed")
				return
			}
			if row, ok := s.providers[id]; ok && !managedEntry(row) {
				fail(w, 409, "file_managed", "Active provider is file-managed")
				return
			}
			if s.device != nil && s.device.cfg.Provider == id && (remove || s.device.cfg.Model != "" && !slices.Contains(body.Models, s.device.cfg.Model)) {
				fail(w, 409, "in_use", "Select another station provider/model first")
				return
			}
			if remove {
				delete(rows, id)
			} else {
				rows[id] = compatibleProvider{ID: id, BaseURL: origin, KeyFile: managedKeyPath(id), Models: body.Models}
			}
			if e = ed.persist(rows); e != nil {
				fail(w, 503, "provider_storage", "Could not confirm durable provider configuration")
				return
			}
			respond(w, 200, map[string]any{"id": id, "restart_required": !sameProviderEntry(s.providers[id], rows[id])})
		})
	}
	m.HandleFunc("PUT /v1/provider-settings/{id}", mutate(false))
	m.HandleFunc("DELETE /v1/provider-settings/{id}", mutate(true))
}
