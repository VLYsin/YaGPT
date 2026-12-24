package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

const issuer = "https://auth.openai.com"
const resource = "https://api.openai.com/v1"
const scopes = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"
const callback = "http://127.0.0.1:1455/auth/callback"

var errInvalidGrant = errors.New("ChatGPT authorization expired; sign in again")

type oauthRecord struct {
	ReauthRequired bool      `json:"reauth_required,omitempty"`
	HostID         string    `json:"host_id"`
	ClientID       string    `json:"client_id"`
	Subject        string    `json:"subject"`
	Email          string    `json:"email"`
	IDToken        string    `json:"id_token"`
	AccessToken    string    `json:"access_token"`
	RefreshToken   string    `json:"refresh_token"`
	Scope          string    `json:"scope"`
	Expires        time.Time `json:"expires"`
}
type tokenResult struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	Scope        string `json:"scope"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}

func randomURL() string {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		panic("secure entropy unavailable")
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
func randomHost() string {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		panic("secure entropy unavailable")
	}
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	return fmt.Sprintf("urn:uuid:%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
func hasScope(s, v string) bool {
	for _, x := range strings.Fields(s) {
		if x == v {
			return true
		}
	}
	return false
}
func readRecord(dir string) (oauthRecord, error) {
	var r oauthRecord
	path := filepath.Join(dir, "account.json")
	fd, e := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if e != nil {
		return r, e
	}
	f := os.NewFile(uintptr(fd), "account")
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return r, errors.New("unsafe account file")
	}
	b, e := readLimited(f, 131072)
	if e != nil {
		return r, e
	}
	e = json.Unmarshal(b, &r)
	return r, e
}
func saveRecord(dir string, r oauthRecord) error {
	f, e := os.CreateTemp(dir, ".account-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if e = f.Chmod(0600); e != nil {
		return e
	}
	if e = json.NewEncoder(f).Encode(r); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(f.Name(), filepath.Join(dir, "account.json"))
}
func accountLock(dir string) (func(), error) {
	f, e := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		f.Close()
		return nil, errors.New("account operation already active")
	}
	return func() { syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, nil
}
func oauthHTTP() *http.Client {
	return &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func exchange(ctx context.Context, v url.Values) (tokenResult, error) {
	var t tokenResult
	req, e := http.NewRequestWithContext(ctx, "POST", issuer+"/api/accounts/oauth/token", strings.NewReader(v.Encode()))
	if e != nil {
		return t, e
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, e := oauthHTTP().Do(req)
	if e != nil {
		return t, errors.New("OpenAI token endpoint unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return t, tokenEndpointError(res.StatusCode, res.Body)
	}
	raw, e := readLimited(res.Body, 131072)
	if e != nil || json.Unmarshal(raw, &t) != nil || t.AccessToken == "" || !strings.EqualFold(t.TokenType, "Bearer") || t.ExpiresIn <= 0 || t.ExpiresIn > 86400 {
		return tokenResult{}, errors.New("invalid OAuth token response")
	}
	return t, nil
}
func tokenEndpointError(status int, body io.Reader) error {
	if status == http.StatusBadRequest {
		raw, e := readLimited(body, 8192)
		var payload struct{ Error string }
		if e == nil && json.Unmarshal(raw, &payload) == nil && payload.Error == "invalid_grant" {
			return errInvalidGrant
		}
	}
	return fmt.Errorf("OpenAI token exchange HTTP %d", status)
}
func validateIdentity(ctx context.Context, token, client, nonce string) (string, string, error) {
	ctx = oidc.ClientContext(ctx, oauthHTTP())
	p, e := oidc.NewProvider(ctx, issuer)
	if e != nil {
		return "", "", errors.New("OpenAI discovery unavailable")
	}
	id, e := p.Verifier(&oidc.Config{ClientID: client, SupportedSigningAlgs: []string{"RS256"}}).Verify(ctx, token)
	if e != nil {
		return "", "", errors.New("identity signature or claims invalid")
	}
	if nonce != "" && subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(nonce)) != 1 {
		return "", "", errors.New("nonce mismatch")
	}
	var c struct {
		Email string `json:"email"`
		AZP   string `json:"azp"`
	}
	if id.Claims(&c) != nil || id.Subject == "" || (len(id.Audience) > 1 && c.AZP != client) {
		return "", "", errors.New("invalid identity claims")
	}
	return id.Subject, c.Email, nil
}
func freshAccess(ctx context.Context, dir string) (chatProfile, error) {
	return freshAccessWith(ctx, dir, exchange)
}
func freshAccessWith(ctx context.Context, dir string, exchange func(context.Context, url.Values) (tokenResult, error)) (chatProfile, error) {
	var p chatProfile
	unlock, e := accountLock(dir)
	if e != nil {
		return p, e
	}
	defer unlock()
	r, e := readRecord(dir)
	if e != nil || r.Subject == "" || r.ClientID == "" || !hasScope(r.Scope, "chatgpt.tokens.use.direct") || !hasScope(r.Scope, "resource.invoke") {
		return p, errors.New("ChatGPT plan not authorized")
	}
	if r.Expires.Before(time.Now().Add(60 * time.Second)) {
		if r.RefreshToken == "" {
			return p, errors.New("sign in again")
		}
		t, e := exchange(ctx, url.Values{"grant_type": {"refresh_token"}, "client_id": {r.ClientID}, "refresh_token": {r.RefreshToken}, "resource": {resource}})
		if e != nil {
			if errors.Is(e, errInvalidGrant) {
				r.ReauthRequired = true
				r.IDToken = ""
				r.RefreshToken = ""
				r.AccessToken = ""
				r.Scope = ""
				r.Expires = time.Time{}
				if err := saveRecord(dir, r); err != nil {
					return p, err
				}
			}
			return p, e
		}
		if t.Scope != "" {
			r.Scope = t.Scope
		}
		if t.IDToken != "" {
			sub, email, e := validateIdentity(ctx, t.IDToken, r.ClientID, "")
			if e != nil || sub != r.Subject {
				return p, errors.New("refresh identity mismatch")
			}
			r.IDToken = t.IDToken
			r.Email = email
		}
		if t.RefreshToken != "" {
			r.RefreshToken = t.RefreshToken
		}
		r.AccessToken = t.AccessToken
		r.Expires = time.Now().Add(time.Duration(t.ExpiresIn) * time.Second)
		if e = saveRecord(dir, r); e != nil {
			return p, e
		}
	}
	if r.AccessToken == "" || !hasScope(r.Scope, "chatgpt.tokens.use.direct") || !hasScope(r.Scope, "resource.invoke") {
		return p, errors.New("ChatGPT plan permission unavailable")
	}
	return chatProfile{AccessToken: r.AccessToken, ExpiresAt: r.Expires}, nil
}
func oauthAsk(ctx context.Context, dir, q string) (string, error) {
	p, e := freshAccess(ctx, dir)
	if e != nil {
		return "", e
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	defer tr.CloseIdleConnections()
	return askChatTransport(ctx, tr, p, q)
}
func signIn(dir string) error {
	return signInFlow(context.Background(), dir, "127.0.0.1:1455", func(link string) {
		fmt.Println("Open this link in your local browser. Continue with ChatGPT:")
		fmt.Println(link)
	})
}

func signInFlow(parent context.Context, dir, listen string, onReady func(string)) error {
	unlock, e := accountLock(dir)
	if e != nil {
		return e
	}
	defer unlock()
	r, e := readRecord(dir)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	if r.HostID == "" {
		r.HostID = randomHost()
		if e = saveRecord(dir, r); e != nil {
			return e
		}
	}
	state, nonce, verifier := randomURL(), randomURL(), randomURL()
	digest := sha256.Sum256([]byte(verifier))
	id := r.ClientID
	if id == "" {
		id = "dynamic_agent_client"
	}
	query := url.Values{"client_id": {id}, "ext_agent_host_id": {r.HostID}, "response_type": {"code"}, "redirect_uri": {callback}, "scope": {scopes}, "resource": {resource}, "state": {state}, "nonce": {nonce}, "code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(digest[:])}}
	if id == "dynamic_agent_client" {
		query.Set("agent_name_hint", "YaGPT Core")
	}
	type outcome struct {
		code, client string
		err          error
	}
	done := make(chan outcome, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/callback", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if req.Host != "127.0.0.1:1455" {
			http.Error(w, "Invalid callback host", 400)
			return
		}
		q := req.URL.Query()
		if req.Method != "GET" || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			http.Error(w, "Invalid authorization state", 400)
			return
		}
		v := outcome{code: q.Get("code"), client: q.Get("client_id")}
		if q.Get("error") != "" || v.code == "" {
			v.err = errors.New("authorization declined or incomplete")
		}
		select {
		case done <- v:
			fmt.Fprintln(w, "Authorization received. Return to YaGPT Core to check whether it succeeded.")
		default:
			http.Error(w, "Authorization already received", 409)
		}
	})
	ln, e := net.Listen("tcp", listen)
	if e != nil {
		return e
	}
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go server.Serve(ln)
	defer server.Close()
	onReady(issuer + "/api/accounts/authorize?" + query.Encode())
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	var v outcome
	select {
	case v = <-done:
	case <-ctx.Done():
		return errors.New("login expired")
	}
	if v.err != nil {
		return v.err
	}
	issuedID, e := resolveIssuedClientID(id, v.client)
	if e != nil {
		return e
	}
	t, e := exchange(ctx, url.Values{"grant_type": {"authorization_code"}, "client_id": {issuedID}, "code": {v.code}, "code_verifier": {verifier}, "redirect_uri": {callback}, "resource": {resource}})
	if e != nil {
		return e
	}
	sub, email, e := validateIdentity(ctx, t.IDToken, issuedID, nonce)
	if e != nil {
		return e
	}
	if r.Subject != "" && r.Subject != sub {
		return errors.New("different account; existing registration kept")
	}
	if !hasScope(t.Scope, "chatgpt.tokens.use.direct") || !hasScope(t.Scope, "resource.invoke") {
		return errors.New("ChatGPT plan usage not authorized")
	}
	r.ReauthRequired = false
	r.ClientID = issuedID
	r.Subject = sub
	r.Email = email
	r.IDToken = t.IDToken
	r.AccessToken = t.AccessToken
	r.RefreshToken = t.RefreshToken
	r.Scope = t.Scope
	r.Expires = time.Now().Add(time.Duration(t.ExpiresIn) * time.Second)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if e = saveRecord(dir, r); e != nil {
		return e
	}
	return nil
}
func signOut(dir string) error {
	unlock, e := accountLock(dir)
	if e != nil {
		return e
	}
	defer unlock()
	r, e := readRecord(dir)
	if e != nil {
		return e
	}
	revoked := true
	if r.RefreshToken != "" {
		v := url.Values{"token": {r.RefreshToken}, "token_type_hint": {"refresh_token"}, "client_id": {r.ClientID}}
		req, e := http.NewRequest("POST", issuer+"/api/accounts/oauth/revoke", strings.NewReader(v.Encode()))
		if e != nil {
			return e
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, e := oauthHTTP().Do(req)
		revoked = e == nil && res.StatusCode == 200
		if res != nil {
			io.Copy(io.Discard, io.LimitReader(res.Body, 8192))
			res.Body.Close()
		}
	}
	r.ReauthRequired = false
	r.IDToken = ""
	r.AccessToken = ""
	r.RefreshToken = ""
	r.Scope = ""
	r.Expires = time.Time{}
	if e = saveRecord(dir, r); e != nil {
		return e
	}
	if !revoked {
		return errors.New("local sign-out complete; remote revocation unconfirmed; disconnect in ChatGPT Settings")
	}
	fmt.Println("Signed out.")
	return nil
}
func authCLI(args []string) error {
	if len(args) != 1 {
		return errors.New("auth login|status|logout")
	}
	dir := "/oauth"
	switch args[0] {
	case "login":
		return signIn(dir)
	case "logout":
		return signOut(dir)
	case "status":
		r, e := readRecord(dir)
		if os.IsNotExist(e) {
			fmt.Println("Not connected")
			return nil
		}
		if e != nil {
			return e
		}
		if r.AccessToken == "" || !hasScope(r.Scope, "chatgpt.tokens.use.direct") {
			fmt.Println("Not connected")
			return nil
		}
		fmt.Println("Account:", r.Email, "; token expires", r.Expires.Format(time.RFC3339))
		return nil
	}
	return errors.New("unknown auth action")
}

// Stage a dynamically issued ID in memory only. Persist it together with a
// successful validated token grant, never on a failed or expired callback.
func resolveIssuedClientID(requested, returned string) (string, error) {
	if requested == "dynamic_agent_client" {
		if !strings.HasPrefix(returned, "oaiapp_") || len(returned) > 256 {
			return "", errors.New("missing or invalid issued client ID")
		}
		return returned, nil
	}
	if returned != "" && returned != requested {
		return "", errors.New("registration mismatch")
	}
	return requested, nil
}
