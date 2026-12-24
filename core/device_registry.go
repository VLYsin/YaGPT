package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Secondary devices never inherit the primary station's household-wide admin proxy.
const extraDeviceLimit = 15

type extraRecord struct {
	ID      string `json:"id"`
	Digest  string `json:"sha256,omitempty"`
	Revoked bool   `json:"revoked,omitempty"`
}
type extraDisk struct {
	Version int           `json:"version"`
	Devices []extraRecord `json:"devices"`
}
type extraRuntime struct {
	telemetryStore
	seen atomic.Int64
}
type deviceRegistry struct {
	mu              sync.RWMutex
	path            string
	s               *core
	records         []extraRecord
	runtime         map[string]*extraRuntime
	dirtyRevocation bool
	syncParent      func(string) error // injectable directory durability boundary
}

func tokenDigest(s string) string { d := sha256.Sum256([]byte(s)); return hex.EncodeToString(d[:]) }
func fixedLowerHex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := range s {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func openDeviceRegistry(path string, s *core) (*deviceRegistry, error) {
	d := &deviceRegistry{path: path, s: s, runtime: make(map[string]*extraRuntime)}
	b, e := readLocalState(path, 8192, 0600)
	if os.IsNotExist(e) {
		return d, nil
	}
	if e != nil {
		return nil, e
	}
	p := json.NewDecoder(bytes.NewReader(b))
	p.DisallowUnknownFields()
	var disk extraDisk
	if p.Decode(&disk) != nil || p.Decode(new(any)) != io.EOF || disk.Version != 1 || len(disk.Devices) > extraDeviceLimit {
		return nil, errors.New("invalid registry format")
	}
	for _, row := range disk.Devices {
		if !d.valid(row, d.records) {
			return nil, errors.New("invalid registry record")
		}
		d.records = append(d.records, row)
		d.runtime[row.ID] = new(extraRuntime)
	}
	return d, nil
}
func (d *deviceRegistry) valid(r extraRecord, rows []extraRecord) bool {
	if !deviceIDPattern.MatchString(r.ID) || strings.EqualFold(r.ID, "admin") || !fixedLowerHex(r.Digest) || r.Digest == tokenDigest(d.s.token) {
		return false
	}
	if d.s.device != nil {
		c := d.s.device.snapshot()
		if strings.EqualFold(r.ID, c.ID) || r.Digest == tokenDigest(c.Token) {
			return false
		}
	}
	for _, other := range rows {
		if strings.EqualFold(r.ID, other.ID) || r.Digest == other.Digest {
			return false
		}
	}
	return true
}
func (d *deviceRegistry) save(rows []extraRecord) error {
	blob, e := json.Marshal(extraDisk{1, rows})
	if e != nil {
		return e
	}
	dir := filepath.Dir(d.path)
	f, e := os.CreateTemp(dir, ".registry-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, e = f.Write(blob); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Rename(f.Name(), d.path); e != nil {
		return e
	}
	syncDir := d.syncParent
	if syncDir == nil {
		syncDir = syncRegistryDirectory
	}
	if e = syncDir(dir); e != nil {
		return e
	}
	d.records = rows
	d.dirtyRevocation = false
	return nil
}
func syncRegistryDirectory(dir string) error {
	fd, e := os.Open(dir)
	if e != nil {
		return e
	}
	e = fd.Sync()
	ce := fd.Close()
	if e != nil {
		return e
	}
	return ce
}

func (d *deviceRegistry) registerAdmin(m *http.ServeMux) {
	m.HandleFunc("GET /v1/device-registry", d.s.protected(func(w http.ResponseWriter, r *http.Request) {
		d.mu.RLock()
		defer d.mu.RUnlock()
		out := []map[string]any{}
		if d.s.device != nil {
			out = append(out, map[string]any{"id": d.s.device.snapshot().ID, "role": "primary", "online": d.s.device.online()})
		}
		for _, row := range d.records {
			state := d.runtime[row.ID]
			t := state.seen.Load()
			out = append(out, map[string]any{"id": row.ID, "role": "secondary", "revoked": row.Revoked, "online": !row.Revoked && t != 0 && time.Since(time.Unix(0, t)) < 35*time.Second, "telemetry": state.latest()})
		}
		sort.Slice(out, func(i, j int) bool { return out[i]["id"].(string) < out[j]["id"].(string) })
		w.Header().Set("Cache-Control", "no-store")
		respond(w, 200, map[string]any{"devices": out})
	}))
	m.HandleFunc("POST /v1/device-registry", d.s.protected(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			ID     string `json:"id"`
			Digest string `json:"token_sha256"`
		}
		if !decode(w, r, &q) {
			return
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		row := extraRecord{q.ID, q.Digest, false}
		if len(d.records) >= extraDeviceLimit || !d.valid(row, d.records) {
			fail(w, 409, "device_registration_rejected", "Invalid, reserved or previously used device identity or credential")
			return
		}
		rows := append(append([]extraRecord{}, d.records...), row)
		if d.save(rows) != nil {
			fail(w, 500, "device_registry_storage", "Could not save registry")
			return
		}
		d.runtime[row.ID] = new(extraRuntime)
		respond(w, 201, map[string]string{"id": row.ID})
	}))
	m.HandleFunc("DELETE /v1/device-registry/{id}", d.s.protected(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		d.mu.Lock()
		defer d.mu.Unlock()
		rows := append([]extraRecord{}, d.records...)
		for i := range rows {
			if rows[i].ID != id {
				continue
			}
			if !rows[i].Revoked {
				rows[i].Revoked = true
				// An uncertain write must never restore access during the running process.
				d.records = rows
				d.dirtyRevocation = true
				d.runtime[id] = new(extraRuntime)
			}
			if d.dirtyRevocation && d.save(rows) != nil {
				fail(w, 503, "device_registry_storage", "Access blocked in memory; retry revocation to confirm durable storage")
				return
			}
			w.WriteHeader(204)
			return
		}
		fail(w, 404, "device_not_found", "Secondary device not found")
	}))
}
func (d *deviceRegistry) handler(primary http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		denied := func() { fail(w, 401, "device_unauthorized", "Device credential required") }
		if len(r.Header.Values("X-Device-ID")) != 1 || len(r.Header.Values("Authorization")) != 1 {
			denied()
			return
		}
		id := r.Header.Get("X-Device-ID")
		if d.s.device != nil && id == d.s.device.snapshot().ID && primary != nil {
			primary.ServeHTTP(w, r)
			return
		}
		auth := r.Header.Get("Authorization")
		tok, ok := strings.CutPrefix(auth, "Bearer ")
		if !ok || !fixedLowerHex(tok) {
			denied()
			return
		}
		digest := tokenDigest(tok)
		d.mu.RLock()
		defer d.mu.RUnlock()
		var state *extraRuntime
		for _, row := range d.records {
			if row.ID == id && !row.Revoked && subtle.ConstantTimeCompare([]byte(digest), []byte(row.Digest)) == 1 {
				state = d.runtime[row.ID]
				break
			}
		}
		if state == nil {
			denied()
			return
		}
		if r.URL.Path == "/device/v1/heartbeat" && (r.Method == "GET" || r.Method == "POST") {
			if r.Method == "POST" && !state.accept(w, r) {
				return
			}
			state.seen.Store(time.Now().UnixNano())
			respond(w, 200, map[string]any{"id": id, "status": "ready", "version": version, "scope": "secondary", "server_time": time.Now().UTC().Format(time.RFC3339Nano)})
			return
		}
		if d.s.jobQueue != nil && d.s.jobQueue.handleDeviceJobs(w, r, id) {
			state.seen.Store(time.Now().UnixNano())
			return
		}
		fail(w, 404, "device_route_not_found", "Route is not available to this station")
	})
}
