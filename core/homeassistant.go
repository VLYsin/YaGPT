package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Only exact, locally configured entities and narrowly typed actions are forwarded.
// The model API is never a principal and cannot invoke these routes by itself.
type haConfig struct {
	Aliases          map[string]string   `json:"aliases,omitempty"`
	URL              string              `json:"url"`
	TokenFile        string              `json:"token_file"` // basename under state/secrets
	AllowPrivateHTTP bool                `json:"allow_private_http,omitempty"`
	Entities         map[string][]string `json:"entities"`
}
type haIntegration struct {
	cfg     haConfig
	secrets string
	client  *http.Client
	status  string
}

var haEntityID = regexp.MustCompile(`^[a-z][a-z0-9_]{0,40}\.[a-z0-9_]{1,100}$`)
var haSecretName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,100}$`)
var haActions = map[string][]string{
	"light": {"turn_on", "turn_off"}, "switch": {"turn_on", "turn_off"},
	"fan": {"turn_on", "turn_off"}, "input_boolean": {"turn_on", "turn_off"},
	"media_player": {"turn_on", "turn_off", "media_play", "media_pause", "media_stop", "media_next_track", "media_previous_track"},
}

func haContains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}
func haLocalIP(host string) bool {
	addr, e := netip.ParseAddr(host)
	return e == nil && (addr.IsPrivate() || addr.IsLoopback())
}
func newHA(dir string) *haIntegration {
	h := &haIntegration{status: "not_configured", secrets: filepath.Join(dir, "secrets")}
	f, e := os.Open(filepath.Join(dir, "homeassistant.json"))
	if os.IsNotExist(e) {
		return h
	}
	h.status = "invalid_config"
	if e != nil {
		return h
	}
	defer f.Close()
	b, e := readLimited(f, 32768)
	if e != nil {
		return h
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var cfg haConfig
	if d.Decode(&cfg) != nil || d.Decode(new(any)) != io.EOF {
		return h
	}
	if !validHAConfig(cfg) {
		return h
	}
	cfg.URL = strings.TrimRight(cfg.URL, "/")
	h.cfg = cfg
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.MaxConnsPerHost = 4
	tr.MaxIdleConnsPerHost = 2
	tr.IdleConnTimeout = 30 * time.Second
	tr.DialContext = (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	h.client = &http.Client{Transport: tr, Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	h.status = "configured"
	return h
}
func validHAConfig(cfg haConfig) bool {
	for id, alias := range cfg.Aliases {
		if _, ok := cfg.Entities[id]; !ok || len(alias) > 160 || len(strings.TrimSpace(alias)) == 0 {
			return false
		}
	}
	u, e := url.Parse(cfg.URL)
	if e != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || (u.Path != "" && u.Path != "/") || u.RawPath != "" || !haSecretName.MatchString(cfg.TokenFile) || len(cfg.Entities) > 32 {
		return false
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && cfg.AllowPrivateHTTP && haLocalIP(u.Hostname())) {
		return false
	}
	for entity, actions := range cfg.Entities {
		if !haEntityID.MatchString(entity) || len(actions) > 8 {
			return false
		}
		domain, _, _ := strings.Cut(entity, ".")
		seen := map[string]bool{}
		for _, action := range actions {
			if !haContains(haActions[domain], action) || seen[action] {
				return false
			}
			seen[action] = true
		}
	}
	return true
}
func (h *haIntegration) token() (string, error) {
	path := filepath.Join(h.secrets, h.cfg.TokenFile)
	fd, e := syscall.Open(path, syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
	if e != nil {
		return "", errors.New("token unavailable")
	}
	f := os.NewFile(uintptr(fd), "HA token")
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 8192 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return "", errors.New("token file invalid")
	}
	raw, e := readLimited(f, 8192)
	v := strings.TrimSpace(string(raw))
	if e != nil || v == "" {
		return "", errors.New("token file invalid")
	}
	for _, c := range v {
		if c <= 32 || c >= 127 {
			return "", errors.New("token file invalid")
		}
	}
	return v, nil
}

type haProblem struct {
	status    int
	code, msg string
}

func (p *haProblem) write(w http.ResponseWriter) { fail(w, p.status, p.code, p.msg) }
func (h *haIntegration) ready() (string, *haProblem) {
	if h.status != "configured" {
		return "", &haProblem{409, h.status, "Configure Home Assistant in state/homeassistant.json"}
	}
	t, e := h.token()
	if e != nil {
		return "", &haProblem{409, "ha_token_unavailable", "Check the Home Assistant token file and permissions"}
	}
	return t, nil
}
func (h *haIntegration) call(ctx context.Context, token, method, path string, body []byte) ([]byte, *haProblem) {
	req, e := http.NewRequestWithContext(ctx, method, h.cfg.URL+path, bytes.NewReader(body))
	if e != nil {
		return nil, &haProblem{502, "ha_request_failed", "Home Assistant request failed"}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, e := h.client.Do(req)
	if e != nil {
		return nil, &haProblem{502, "ha_unreachable", "Home Assistant did not respond; check connectivity and state before retrying an action"}
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 200: // documented status for all used upstream endpoints
	case 401, 403:
		return nil, &haProblem{502, "ha_access_denied", "Check token and permissions in Home Assistant"}
	case 404:
		return nil, &haProblem{404, "ha_not_found", "Entity or service is unavailable in Home Assistant"}
	default:
		return nil, &haProblem{502, "ha_upstream_error", "Home Assistant returned an error"}
	}
	// Service calls may return full changed entities; never collect or forward them.
	if method == "POST" {
		return nil, nil
	}
	raw, e := readLimited(res.Body, 65536)
	if e != nil {
		return nil, &haProblem{502, "ha_invalid_response", "Invalid Home Assistant response"}
	}
	return raw, nil
}

type haState struct {
	EntityID string   `json:"entity_id"`
	Name     string   `json:"name"`
	State    string   `json:"state"`
	Actions  []string `json:"actions"`
}

func (s *core) registerHomeAssistant(m *http.ServeMux) { s.registerHARoutes(m, newHA(dataDir)) }
func (s *core) registerHARoutes(m *http.ServeMux, h *haIntegration) {
	store := &haStore{h: h, dir: filepath.Dir(h.secrets)}
	s.registerHASettings(m, store)
	route := func(pattern string, f func(*haIntegration, http.ResponseWriter, *http.Request)) {
		m.HandleFunc(pattern, s.protected(func(w http.ResponseWriter, r *http.Request) {
			store.mu.RLock()
			defer store.mu.RUnlock()
			f(store.h, w, r)
		}))
	}
	route("POST /v1/ha/read-state", haReadState)
	route("GET /v1/ha/status", func(h *haIntegration, w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]any{"configured": h.status == "configured", "status": h.status, "entity_count": len(h.cfg.Entities)})
	})
	route("POST /v1/ha/check", func(h *haIntegration, w http.ResponseWriter, r *http.Request) {
		token, problem := h.ready()
		if problem != nil {
			problem.write(w)
			return
		}
		b, p := h.call(r.Context(), token, "GET", "/api/", nil)
		if p != nil {
			p.write(w)
			return
		}
		var v struct{ Message string }
		if json.Unmarshal(b, &v) != nil || v.Message == "" {
			fail(w, 502, "ha_invalid_response", "Invalid Home Assistant API response")
			return
		}
		respond(w, 200, map[string]bool{"connected": true})
	})
	route("GET /v1/ha/entities", func(h *haIntegration, w http.ResponseWriter, r *http.Request) {
		token, problem := h.ready()
		if problem != nil {
			problem.write(w)
			return
		}
		// Request only selected entity states, never the entire household inventory.
		ids := make([]string, 0, len(h.cfg.Entities))
		for id := range h.cfg.Entities {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		out := make([]haState, 0, len(ids))
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		for _, id := range ids {
			b, p := h.call(ctx, token, "GET", "/api/states/"+id, nil)
			if p != nil && p.status == 404 {
				out = append(out, haState{id, id, "unavailable", []string{}})
				continue
			}
			if p != nil {
				p.write(w)
				return
			}
			var v struct {
				EntityID   string `json:"entity_id"`
				State      string
				Attributes struct {
					FriendlyName string `json:"friendly_name"`
				}
			}
			if json.Unmarshal(b, &v) != nil || v.EntityID != id || len(v.State) > 1024 || len(v.Attributes.FriendlyName) > 1024 {
				fail(w, 502, "ha_invalid_response", "Invalid Home Assistant entity state")
				return
			}
			name := v.Attributes.FriendlyName
			if name == "" {
				name = id
			}
			out = append(out, haState{id, name, v.State, append([]string{}, h.cfg.Entities[id]...)})
		}
		respond(w, 200, out)
	})
	route("POST /v1/ha/action", func(h *haIntegration, w http.ResponseWriter, r *http.Request) {
		var q struct {
			EntityID string `json:"entity_id"`
			Action   string `json:"action"`
		}
		if !decode(w, r, &q) {
			return
		}
		if !haEntityID.MatchString(q.EntityID) || q.Action == "" {
			fail(w, 400, "invalid_action", "Specify an entity and action")
			return
		}
		if h.status != "configured" {
			fail(w, 409, h.status, "Configure Home Assistant first")
			return
		}
		if !haContains(h.cfg.Entities[q.EntityID], q.Action) {
			fail(w, 403, "ha_action_not_allowed", "Action is not enabled for this entity")
			return
		}
		token, problem := h.ready()
		if problem != nil {
			problem.write(w)
			return
		}
		domain, _, _ := strings.Cut(q.EntityID, ".")
		body, _ := json.Marshal(map[string]string{"entity_id": q.EntityID})
		_, p := h.call(r.Context(), token, "POST", "/api/services/"+domain+"/"+q.Action, body)
		if p != nil {
			p.write(w)
			return
		}
		respond(w, 200, map[string]any{"entity_id": q.EntityID, "action": q.Action, "accepted": true})
	})
}
