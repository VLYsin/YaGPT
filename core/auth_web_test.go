package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestWebAuthLocalOnly(t *testing.T) {
	a := &webAuth{dir: t.TempDir(), listen: "127.0.0.1:0"}
	mux := http.NewServeMux()
	a.register(mux)
	call := func(method, op string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, "/v1/auth/chatgpt/"+op, nil))
		return w
	}
	if w := call("GET", "start"); w.Code != 405 {
		t.Fatal(w.Code)
	}
	w := call("POST", "start")
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	var info struct {
		URL string `json:"authorize_url"`
	}
	if json.Unmarshal(w.Body.Bytes(), &info) != nil {
		t.Fatal("invalid json")
	}
	u, e := url.Parse(info.URL)
	if e != nil || u.Host != "auth.openai.com" || u.Query().Get("redirect_uri") != callback || u.Query().Get("code_challenge_method") != "S256" || len(u.Query().Get("state")) < 40 || len(u.Query().Get("nonce")) < 40 || u.Query().Get("code_verifier") != "" {
		t.Fatal("bad authorization parameters")
	}
	if w = call("POST", "start"); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w = call("GET", "status"); !strings.Contains(w.Body.String(), `"pending":true`) || strings.Contains(w.Body.String(), u.Query().Get("state")) {
		t.Fatal("pending state leaked or absent")
	}
	if w = call("POST", "cancel"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	select {
	case <-a.done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel failed")
	}
	st, e := os.Stat(a.dir + "/account.json")
	if e != nil || st.Mode().Perm() != 0600 {
		t.Fatal("unsafe profile")
	}
	if w = call("GET", "status"); !strings.Contains(w.Body.String(), `"pending":false`) {
		t.Fatal("pending not cleared")
	}
	if w = call("POST", "logout"); w.Code != 200 {
		t.Fatal(w.Code)
	}
}
