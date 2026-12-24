package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type haReadTransport func(*http.Request) (*http.Response, error)

func (f haReadTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHAReadonlyVoice(t *testing.T) {
	h, _ := haFixture(t, "https://ha.invalid", func(c *haConfig) {
		c.Aliases = map[string]string{"light.test": "свет", "sensor.test": "датчик"}
		c.Entities["light.test"] = nil
	})
	hits := 0
	reply := `{"entity_id":"light.test","state":"off","attributes":{"note":"PRIVATE"}}`
	h.client.Transport = haReadTransport(func(r *http.Request) (*http.Response, error) {
		hits++
		if r.Method != "GET" || r.URL.String() != "https://ha.invalid/api/states/light.test" {
			t.Fatalf("unexpected %s %s", r.Method, r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})
	s := &core{token: "demo"}
	m := http.NewServeMux()
	m.HandleFunc("POST "+haReadPath, s.protected(func(w http.ResponseWriter, r *http.Request) { haReadState(h, w, r) }))
	for _, tc := range []struct {
		text                   string
		execute, matched, done bool
		hits                   int
		message                string
	}{
		{"Включён ли свет?", false, true, false, 0, "не отправлен"},
		{"горит ли свет", true, true, true, 1, "выключено"},
		{"включён ли светик", true, true, false, 1, "нет в списке"},
		{"включён ли датчик", true, true, false, 1, "нет в списке"},
		{"включён ли свет и включи свет", true, false, false, 1, ""},
	} {
		out, ok := s.haReadVoice(context.Background(), m, tc.text, tc.execute)
		if ok != tc.matched || out.Executed != tc.done || hits != tc.hits || !strings.Contains(out.Text, tc.message) {
			t.Fatalf("%q %+v hits=%d", tc.text, out, hits)
		}
	}
	h.cfg.Aliases["sensor.test"] = "свет"
	out, _ := s.haReadVoice(context.Background(), m, "горит ли свет", true)
	if out.Executed || hits != 1 {
		t.Fatal("ambiguous device was read")
	}
	delete(h.cfg.Aliases, "sensor.test")
	for _, body := range []string{`{"entity_id":"light.test","state":"PRIVATE"}`, `{"entity_id":"light.other","state":"on","private":"PRIVATE"}`, "PRIVATE"} {
		reply = body
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", haReadPath, strings.NewReader(`{"name":"свет"}`))
		haReadState(h, w, r)
		if strings.Contains(w.Body.String(), "PRIVATE") || strings.Contains(w.Body.String(), "light.other") {
			t.Fatal("raw data leaked")
		}
		if body[0] != '{' && w.Code != 502 {
			t.Fatal("accepted bad JSON")
		}
	}
}
