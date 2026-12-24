package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
)

type newsFake func(*http.Request) (*http.Response, error)

func (f newsFake) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestNewsParse(t *testing.T) {
	for _, s := range []string{"<rss><channel><item><title>A &amp; B</title></item></channel></rss>", "<feed xmlns='http://www.w3.org/2005/Atom'><entry><title>A &amp; B</title></entry></feed>"} {
		a, e := newsTitles([]byte(s))
		if e != nil || len(a) != 1 || a[0] != "A & B" {
			t.Fatalf("%v %v", a, e)
		}
	}
	for _, s := range []string{"<!DOCTYPE rss><rss/>", "<rss><channel><item><title>A</title></item></channel></rss><feed/>", "<rss><channel><item><title><b>A</b></title></item></channel></rss>", strings.Repeat("x", newsMaxBytes+1)} {
		if _, e := newsTitles([]byte(s)); e == nil {
			t.Fatal("accepted invalid feed")
		}
	}
}
func TestNewsEgress(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "169.254.169.254", "10.0.0.2", "100.64.10.1", "192.0.2.1", "198.18.0.2", "224.1.1.1", "::1", "fc00::1", "255.255.255.255"} {
		if newsPublic(netip.MustParseAddr(s)) {
			t.Fatal(s)
		}
	}
	if !newsPublic(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("public")
	}
}
func TestNewsExplicitOnly(t *testing.T) {
	s := testCore(t)
	n := newNews(filepath.Join(t.TempDir(), "news.json"))
	m := http.NewServeMux()
	s.registerNewsService(m, n)
	calls := 0
	n.transport = func(src newsSource) http.RoundTripper {
		return newsFake(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.String() != newsCatalog[0].URL || r.Header.Get("Authorization") != "" {
				t.Fatal("unexpected outbound")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("<rss><channel><item><title>Тест</title></item></channel></rss>")), Header: http.Header{}}, nil
		})
	}
	invoke := func(method, path, body string, auth bool) int {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if auth {
			r.Header.Set("Authorization", "Bearer "+s.token)
		}
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		return w.Code
	}
	if invoke("GET", "/v1/news/settings", "", false) != 401 || invoke("POST", "/v1/news/headlines", `{"execute":true}`, true) != 409 || invoke("PUT", "/v1/news/settings", `{"source":"https://127.0.0.1"}`, true) != 400 || invoke("PUT", "/v1/news/settings", `{"source":"habr"}`, true) != 200 {
		t.Fatal("setup")
	}
	o, ok := s.newsVoiceCommand(context.Background(), m, "новости", false)
	if !ok || o.Executed || calls != 0 {
		t.Fatal("preview requests data")
	}
	if invoke("POST", "/v1/news/headlines", `{}`, true) != 400 || calls != 0 {
		t.Fatal("implicit fetch")
	}
	o, ok = s.newsVoiceCommand(context.Background(), m, "новости", true)
	if !ok || !o.Executed || !strings.Contains(o.Text, "Тест") || calls != 1 {
		t.Fatal(o, calls)
	}
	n.transport = func(newsSource) http.RoundTripper {
		return newsFake(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://example.test/"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
		})
	}
	if invoke("POST", "/v1/news/headlines", `{"execute":true}`, true) != 502 {
		t.Fatal("redirect accepted")
	}
}
