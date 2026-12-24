package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"sync"
	"time"
)

// Register only on the bearer-protected admin mux, never on a device mux.
func registerAuthWeb(m *http.ServeMux, dir string) {
	listen := "127.0.0.1:1455"
	if os.Getenv("YAGPT_CONTAINER_CALLBACK") == "1" {
		listen = "0.0.0.0:1455"
	}
	a := &webAuth{dir: dir, listen: listen}
	a.register(m)
}

type webAuth struct {
	mu          sync.Mutex
	dir, listen string
	cancel      context.CancelFunc
	state       string
	done        chan struct{}
}

func (a *webAuth) register(m *http.ServeMux) {
	for _, op := range []string{"status", "start", "cancel", "logout"} {
		op := op
		m.HandleFunc("/v1/auth/chatgpt/"+op, func(w http.ResponseWriter, r *http.Request) { a.handle(w, r, op) })
	}
}
func authReply(w http.ResponseWriter, n int, obj any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(n)
	_ = json.NewEncoder(w).Encode(obj)
}
func (a *webAuth) handle(w http.ResponseWriter, r *http.Request, op string) {
	w.Header().Set("Cache-Control", "no-store")
	if (op == "status" && r.Method != "GET") || (op != "status" && r.Method != "POST") {
		http.Error(w, "Method not allowed", 405)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	switch op {
	case "status":
		p, e := readRecord(a.dir)
		if e != nil && !os.IsNotExist(e) {
			authReply(w, 500, map[string]string{"error": "profile_unavailable"})
			return
		}
		linked := p.AccessToken != "" && hasScope(p.Scope, "resource.invoke") && hasScope(p.Scope, "chatgpt.tokens.use.direct")
		state := a.state
		if p.ReauthRequired && a.cancel == nil {
			state = "reauth_required"
		}
		authReply(w, 200, map[string]any{"connected": linked && (time.Now().Before(p.Expires) || p.RefreshToken != ""), "pending": a.cancel != nil, "state": state})
	case "start":
		if a.cancel != nil {
			authReply(w, 409, map[string]string{"error": "login_pending"})
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		ready := make(chan string, 1)
		out := make(chan error, 1)
		a.done = make(chan struct{})
		a.cancel = cancel
		a.state = "pending"
		go func() {
			e := signInFlow(ctx, a.dir, a.listen, func(u string) { ready <- u })
			out <- e
			a.mu.Lock()
			defer a.mu.Unlock()
			switch {
			case ctx.Err() != nil:
				a.state = "cancelled_or_expired"
			case e != nil:
				a.state = "failed"
			default:
				a.state = "connected"
			}
			cancel()
			a.cancel = nil
			close(a.done)
		}()
		select {
		case u := <-ready:
			authReply(w, 200, map[string]any{"authorize_url": u, "pending": true})
		case <-out:
			authReply(w, 409, map[string]string{"error": "login_unavailable"})
		case <-r.Context().Done():
			cancel()
		}
	case "cancel":
		if a.cancel != nil {
			a.cancel()
			a.state = "cancelling"
		}
		authReply(w, 200, map[string]bool{"accepted": true})
	case "logout":
		if a.cancel != nil {
			authReply(w, 409, map[string]string{"error": "cancel_login_first"})
			return
		}
		if e := signOut(a.dir); e != nil && !os.IsNotExist(e) {
			authReply(w, 502, map[string]string{"error": "check_local_status_and_remote_revocation"})
			return
		}
		a.state = "signed_out"
		authReply(w, 200, map[string]bool{"connected": false})
	}
}
