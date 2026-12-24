package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

type radioEntry struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	URL   string `json:"url"`
}
type radioStore struct {
	mu   sync.Mutex
	path string
}

const radioMax = 64

var radioID = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,47}$")
var radioDNS = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
var radioTLD = regexp.MustCompile("^[a-z]{2,63}$")
var radioURL = regexp.MustCompile("^https://[a-zA-Z0-9./:_~-]+$")

func validRadio(e radioEntry) bool {
	if !radioID.MatchString(e.ID) || e.Label == "" || strings.TrimSpace(e.Label) != e.Label || utf8.RuneCountInString(e.Label) > 80 || strings.IndexFunc(e.Label, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return false
	}
	// Direct, public, credential-free HTTPS URLs only. No nested URLs, playlists, percent escapes or query strings.
	if len(e.URL) > 1024 || !radioURL.MatchString(e.URL) {
		return false
	}
	u, err := url.ParseRequestURI(e.URL)
	if err != nil || u.Host == "" || u.User != nil || u.Host != u.Hostname() && u.Host != u.Hostname()+":443" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	parts := strings.Split(host, ".")
	if len(host) > 253 || len(parts) < 2 || !radioTLD.MatchString(parts[len(parts)-1]) {
		return false
	}
	for _, p := range parts {
		if !radioDNS.MatchString(p) {
			return false
		}
	}
	for _, s := range []string{"localhost", "local", "internal", "lan", "home", "arpa", "onion"} {
		if parts[len(parts)-1] == s {
			return false
		}
	}
	return true
}
func (s *radioStore) read() (map[string]radioEntry, error) {
	m := map[string]radioEntry{}
	b, err := readLocalState(s.path, 256<<10, 0)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var entries []radioEntry
	if d.Decode(&entries) != nil || entries == nil || len(entries) > radioMax || d.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid catalog")
	}
	for _, e := range entries {
		if _, dupe := m[e.ID]; dupe || !validRadio(e) {
			return nil, errors.New("invalid entry")
		}
		m[e.ID] = e
	}
	return m, nil
}
func radioList(m map[string]radioEntry) []radioEntry {
	a := make([]radioEntry, 0, len(m))
	for _, v := range m {
		a = append(a, v)
	}
	sort.Slice(a, func(i, j int) bool { return a[i].ID < a[j].ID })
	return a
}
func (s *radioStore) save(m map[string]radioEntry) error {
	dir := filepath.Dir(s.path)
	f, err := os.CreateTemp(dir, ".radio-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	err = json.NewEncoder(f).Encode(radioList(m))
	if err == nil {
		err = f.Sync()
	}
	ce := f.Close()
	if err != nil {
		return err
	}
	if ce != nil {
		return ce
	}
	if err = os.Rename(name, s.path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
func (s *core) registerRadio(m *http.ServeMux) {
	s.registerRadioStore(m, &radioStore{path: filepath.Join(dataDir, "radio.json")})
}
func (s *core) registerRadioStore(m *http.ServeMux, st *radioStore) {
	h := s.protected(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.PathValue("id")
		if id != "" && !radioID.MatchString(id) {
			fail(w, 400, "invalid_radio_id", "Invalid station ID")
			return
		}
		var v radioEntry
		if r.Method == http.MethodPut {
			if !decode(w, r, &v) {
				return
			}
			if !validRadio(v) {
				fail(w, 400, "invalid_radio_entry", "Use a public HTTPS stream, valid ID and display name")
				return
			}
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		entries, err := st.read()
		if err != nil {
			fail(w, 500, "radio_read_failed", "Radio catalog is unavailable")
			return
		}
		switch r.Method {
		case http.MethodGet:
			if id == "" {
				respond(w, 200, map[string]any{"entries": radioList(entries)})
				return
			}
			e, ok := entries[id]
			if !ok {
				fail(w, 404, "radio_not_found", "Unknown station")
				return
			}
			respond(w, 200, e)
			return
		case http.MethodPut:
			if _, ok := entries[v.ID]; !ok && len(entries) >= radioMax {
				fail(w, 409, "radio_limit", "Station limit reached")
				return
			}
			entries[v.ID] = v
		case http.MethodDelete:
			if _, ok := entries[id]; !ok {
				fail(w, 404, "radio_not_found", "Unknown station")
				return
			}
			delete(entries, id)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if err = st.save(entries); err != nil {
			fail(w, 500, "radio_write_failed", "Could not save radio catalog")
			return
		}
		if r.Method == http.MethodPut {
			respond(w, 200, v)
			return
		}
		w.WriteHeader(204)
	})
	for _, p := range []string{"GET /v1/radio", "PUT /v1/radio", "GET /v1/radio/{id}", "DELETE /v1/radio/{id}"} {
		m.HandleFunc(p, h)
	}
}
