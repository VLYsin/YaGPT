package main

import (
	"net/http"
	"strings"
	"time"
)

// A grant is process-local, originates only from explicit admin dialog dispatch,
// and is consumed exactly once, even if its associated session is later deleted.
type dialogGrant struct {
	owner string
	until time.Time
}

const dialogTTL = 60 * time.Second

func (st *sessionStore) grantDialog(job, owner string, expires time.Time) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	if !jobHex(job) || !ownerPattern.MatchString(owner) || strings.EqualFold(owner, "admin") || !expires.After(now) {
		return false
	}
	if st.grants == nil {
		st.grants = make(map[string]dialogGrant)
	}
	for k, g := range st.grants {
		if !g.until.After(now) {
			delete(st.grants, k)
		}
	}
	if len(st.grants) >= 32 {
		return false
	}
	if _, ok := st.grants[job]; ok {
		return false
	}
	st.grants[job] = dialogGrant{owner, minTime(expires, now.Add(dialogTTL))}
	return true
}
func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
func (st *sessionStore) openDialog(job, owner, p, m string) (sessionInfo, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	g, ok := st.grants[job]
	now := time.Now()
	if !ok || g.owner != owner || !g.until.After(now) {
		return sessionInfo{}, errSessionMissing
	}
	if !st.enabled {
		delete(st.grants, job)
		return sessionInfo{}, nil
	}
	if m == "" {
		return sessionInfo{}, errMessages
	}
	for _, c := range st.items {
		if c.Owner == owner && !c.dialogUntil.IsZero() && now.Before(c.Expires) {
			return sessionInfo{}, errSessionFull
		}
	}
	info, e := st.createLocked(owner, p, m, now.Add(dialogTTL))
	if e == nil {
		delete(st.grants, job)
	}
	return info, e
}
func (st *sessionStore) closeDialog(owner, id string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	c := st.items[id]
	if c == nil || c.Owner != owner || c.dialogUntil.IsZero() {
		return errSessionMissing
	}
	st.removeLocked(c)
	return nil
}
func (s *core) handleDialogSessions(w http.ResponseWriter, r *http.Request, cfg deviceConfig) bool {
	const base = "/device/v1/dialog-sessions"
	path := r.URL.Path
	if path != base && !strings.HasPrefix(path, base+"/") {
		return false
	}
	switch {
	case r.Method == "POST" && path == base:
		var req struct {
			Job string `json:"job_id"`
		}
		if !decode(w, r, &req) {
			return true
		}
		if !jobHex(req.Job) {
			sessionFailure(w, errSessionMissing)
			return true
		}
		m := cfg.Model
		if cfg.Provider == "mock" && m == "" {
			m = "mock"
		}
		v, e := s.sessions.openDialog(req.Job, cfg.ID, cfg.Provider, m)
		if e != nil {
			sessionFailure(w, e)
			return true
		}
		if v.ID == "" {
			respond(w, 200, map[string]string{"mode": "stateless"})
			return true
		}
		respond(w, 201, v)
	case r.Method == "DELETE" && strings.HasPrefix(path, base+"/"):
		id := strings.TrimPrefix(path, base+"/")
		if !jobHex(id) {
			sessionFailure(w, errSessionMissing)
			return true
		}
		if e := s.sessions.closeDialog(cfg.ID, id); e != nil {
			sessionFailure(w, e)
			return true
		}
		w.WriteHeader(204)
	default:
		fail(w, 405, "method_not_allowed", "Unsupported dialog operation")
	}
	return true
}
