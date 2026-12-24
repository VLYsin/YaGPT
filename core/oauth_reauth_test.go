package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Invalid grants require a new consent flow; transient failures retain the renewable session.
func TestRefreshGrantAndStatus(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		invalid bool
	}{
		{"invalid", tokenEndpointError(400, strings.NewReader(`{"error":"invalid_grant","error_description":"SECRET"}`)), true},
		{"upstream", tokenEndpointError(503, strings.NewReader(`{"error":"invalid_grant"}`)), false},
		{"other", tokenEndpointError(400, strings.NewReader(`{"error":"invalid_client"}`)), false},
		{"network", errors.New("offline"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if errors.Is(tc.err, errInvalidGrant) != tc.invalid || strings.Contains(tc.err.Error(), "SECRET") {
				t.Fatal("error classification")
			}
			dir := t.TempDir()
			r := oauthRecord{ClientID: "client", HostID: "host", Subject: "sub", IDToken: "id", AccessToken: "access", RefreshToken: "refresh", Scope: scopes, Expires: time.Unix(1, 0)}
			if err := saveRecord(dir, r); err != nil {
				t.Fatal(err)
			}
			_, err := freshAccessWith(context.Background(), dir, func(context.Context, url.Values) (tokenResult, error) { return tokenResult{}, tc.err })
			if !errors.Is(err, tc.err) {
				t.Fatalf("unexpected error: %v", err)
			}
			got, err := readRecord(dir)
			if err != nil {
				t.Fatal(err)
			}
			if got.ReauthRequired != tc.invalid || got.HostID != r.HostID || got.Subject != r.Subject || got.ClientID != r.ClientID {
				t.Fatal("registration/status changed incorrectly")
			}
			if tc.invalid {
				if got.AccessToken != "" || got.RefreshToken != "" || got.IDToken != "" || got.Scope != "" || !got.Expires.IsZero() {
					t.Fatal("stale credentials retained")
				}
			} else if got.AccessToken != r.AccessToken || got.RefreshToken != r.RefreshToken {
				t.Fatal("transient failure discarded credentials")
			}
			a := webAuth{dir: dir, state: "connected"}
			w := httptest.NewRecorder()
			a.handle(w, httptest.NewRequest("GET", "/v1/auth/chatgpt/status", nil), "status")
			var status struct {
				Connected bool
				State     string
			}
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &status) != nil || status.Connected == tc.invalid || (status.State == "reauth_required") != tc.invalid {
				t.Fatal("wrong public status")
			}
		})
	}
}
