package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProviderEditorStaging(t *testing.T) {
	c := testCore(t)
	path := filepath.Join(t.TempDir(), "providers.json")
	m := http.NewServeMux()
	c.registerProviderAdmin(m, path)
	req := func(method, url, body string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, url, strings.NewReader(body))
		if auth {
			r.Header.Set("Authorization", "Bearer "+c.token)
		}
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		return w
	}
	const id = "/v1/provider-settings/deepseek"
	if x := req("GET", "/v1/provider-settings", "", false); x.Code != 401 {
		t.Fatal(x.Code)
	}
	for _, bad := range []string{`{"models":[]}`, `{"models":["m","m"]}`, `{"models":["foo"],"base_url":"http://127.0.0.1"}`, `{"models":["foo"],"key_file":"/state/api-token"}`, `{"models":["foo"],"key":"fixture-secret"}`} {
		if x := req("PUT", id, bad, true); x.Code != 400 || strings.Contains(x.Body.String(), "fixture-secret") {
			t.Fatal(x.Code)
		}
	}
	if x := req("PUT", id, `{"models":["fixture/model-a"]}`, true); x.Code != 200 || !strings.Contains(x.Body.String(), `"restart_required":true`) {
		t.Fatal(x.Code, x.Body.String())
	}
	if len(c.providers) != 0 {
		t.Fatal("mutated running catalog")
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0600 {
		t.Fatal(st.Mode())
	}
	if !stagedProviderPermits(path, "deepseek", "fixture/model-a") || stagedProviderPermits(path, "deepseek", "wrong") {
		t.Fatal("next-boot validation")
	}
	c.device = &deviceGateway{cfg: deviceConfig{ID: "test", Provider: "deepseek", Model: "fixture/model-a"}}
	if x := req("DELETE", id, "", true); x.Code != 409 {
		t.Fatal(x.Code)
	}
	if x := req("PUT", id, `{"models":["other-model"]}`, true); x.Code != 409 {
		t.Fatal(x.Code)
	}
	c.device = nil
	if x := req("GET", "/v1/provider-settings", "", true); x.Code != 200 || strings.Contains(x.Body.String(), "/state/") {
		t.Fatal(x.Code)
	}
	if x := req("DELETE", id, "", true); x.Code != 200 {
		t.Fatal(x.Code)
	}
	if stagedProviderPermits(path, "deepseek", "") {
		t.Fatal("deleted profile selectable")
	}
	if err := os.WriteFile(path, []byte(`[{"id":"deepseek","base_url":"https://operator.invalid/v1","models":["custom"]}]`), 0600); err != nil {
		t.Fatal(err)
	}
	if x := req("DELETE", id, "", true); x.Code != 409 {
		t.Fatal("overrode operator preset", x.Code)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	target := path + ".manual"
	os.WriteFile(target, []byte("[]"), 0600)
	os.Symlink(target, path)
	if x := req("PUT", id, `{"models":["m"]}`, true); x.Code != 503 {
		t.Fatal("followed symlink", x.Code)
	}
}
