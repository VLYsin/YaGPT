package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

// No user-controlled outbound URL, credentials, HTTP proxy or redirects.
type newsSource struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

var newsCatalog = []newsSource{
	{"habr", "Хабр: статьи", "https://habr.com/ru/rss/articles/?fl=ru"},
	{"nasa", "NASA: пресс-релизы", "https://www.nasa.gov/news-release/feed/"},
}

func newsByID(id string) (newsSource, bool) {
	for _, s := range newsCatalog {
		if s.ID == id {
			return s, true
		}
	}
	return newsSource{}, false
}

var newsSpecial = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
}

func newsPublic(a netip.Addr) bool {
	if !a.Is4() || !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() {
		return false
	}
	for _, p := range newsSpecial {
		if p.Contains(a) {
			return false
		}
	}
	return true
}
func newsTransport(src newsSource) http.RoundTripper {
	u, _ := url.Parse(src.URL)
	host := u.Hostname()
	return &http.Transport{Proxy: nil, DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16 << 10, TLSHandshakeTimeout: 3 * time.Second, ResponseHeaderTimeout: 4 * time.Second,
		TLSClientConfig: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			h, p, e := net.SplitHostPort(addr)
			if e != nil || h != host || p != "443" {
				return nil, errors.New("news target rejected")
			}
			ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
			if e != nil || len(ips) == 0 {
				return nil, errors.New("news DNS unavailable")
			}
			for _, ip := range ips {
				if !newsPublic(ip.Unmap()) {
					return nil, errors.New("news DNS target rejected")
				}
			}
			d := net.Dialer{Timeout: 3 * time.Second}
			return d.DialContext(ctx, "tcp4", net.JoinHostPort(ips[0].Unmap().String(), "443"))
		}}
}

const newsMaxBytes = 512 << 10

func newsTitles(b []byte) ([]string, error) {
	bad := errors.New("invalid news XML")
	if len(b) == 0 || len(b) > newsMaxBytes {
		return nil, bad
	}
	d := xml.NewDecoder(strings.NewReader(string(b)))
	d.Strict = true
	stack := []string{}
	out := []string{}
	seen := map[string]bool{}
	var title strings.Builder
	capDepth := 0
	drop := false
	root := ""
	closed := false
	for n := 0; n < 40000; n++ {
		tt, e := d.Token()
		if e == io.EOF {
			if !closed || len(out) == 0 {
				return nil, bad
			}
			return out, nil
		}
		if e != nil {
			return nil, bad
		}
		switch t := tt.(type) {
		case xml.Directive:
			return nil, bad
		case xml.ProcInst:
			if t.Target != "xml" || root != "" {
				return nil, bad
			}
		case xml.StartElement:
			if len(stack) >= 32 || closed {
				return nil, bad
			}
			stack = append(stack, t.Name.Local)
			if len(stack) == 1 {
				root = stack[0]
				if root != "rss" && root != "feed" {
					return nil, bad
				}
			}
			if capDepth > 0 {
				drop = true
				continue
			}
			if len(out) < 8 && (len(stack) == 4 && root == "rss" && stack[1] == "channel" && stack[2] == "item" && stack[3] == "title" || len(stack) == 3 && root == "feed" && stack[1] == "entry" && stack[2] == "title") {
				title.Reset()
				capDepth = len(stack)
				drop = false
			}
		case xml.CharData:
			if len(stack) == 0 && strings.TrimSpace(string(t)) != "" {
				return nil, bad
			}
			if capDepth > 0 && !drop {
				if title.Len()+len(t) > 600 {
					drop = true
				} else {
					title.Write(t)
				}
			}
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, bad
			}
			if capDepth == len(stack) {
				v := strings.Join(strings.Fields(title.String()), " ")
				if !drop && v != "" && utf8.RuneCountInString(v) <= 180 && !strings.ContainsAny(v, "<>") && strings.IndexFunc(v, func(r rune) bool { return !unicode.IsPrint(r) }) < 0 && !seen[v] {
					out = append(out, v)
					seen[v] = true
				}
				capDepth = 0
			}
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				closed = true
			}
		}
	}
	return nil, bad
}

type newsSelection struct {
	Source string `json:"source"`
}
type newsResult struct {
	Source    string    `json:"source"`
	Titles    []string  `json:"titles"`
	FetchedAt time.Time `json:"fetched_at"`
}
type newsService struct {
	mu        sync.Mutex
	path      string
	transport func(newsSource) http.RoundTripper
	gate      chan struct{}
}

func newNews(path string) *newsService {
	return &newsService{path: path, transport: newsTransport, gate: make(chan struct{}, 1)}
}
func (n *newsService) load() (newsSelection, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	var q newsSelection
	f, e := os.OpenFile(n.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(e) {
		return q, nil
	}
	if e != nil {
		return q, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 {
		return q, errors.New("invalid news setting")
	}
	b, e := readLimited(f, 512)
	if e != nil || json.Unmarshal(b, &q) != nil {
		return q, errors.New("invalid news setting")
	}
	if _, ok := newsByID(q.Source); q.Source != "" && !ok {
		return q, errors.New("invalid news source")
	}
	return q, nil
}
func (n *newsService) save(q newsSelection) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	f, e := os.CreateTemp(filepath.Dir(n.path), ".news-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if e = json.NewEncoder(f).Encode(q); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Rename(f.Name(), n.path); e != nil {
		return e
	}
	d, e := os.Open(filepath.Dir(n.path))
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}
func (n *newsService) fetch(ctx context.Context, src newsSource) (newsResult, error) {
	var out newsResult
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "GET", src.URL, nil)
	if e != nil {
		return out, e
	}
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml, text/xml")
	req.Header.Set("User-Agent", "YaGPT-Core-News/1")
	res, e := n.transport(src).RoundTrip(req)
	if e != nil {
		return out, e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.ContentLength > newsMaxBytes || res.Header.Get("Content-Encoding") != "" {
		return out, errors.New("news response rejected")
	}
	b, e := readLimited(res.Body, newsMaxBytes)
	if e != nil {
		return out, e
	}
	titles, e := newsTitles(b)
	if e != nil {
		return out, e
	}
	return newsResult{src.ID, titles, time.Now().UTC()}, nil
}
func (s *core) registerNews(m *http.ServeMux) {
	s.registerNewsService(m, newNews(filepath.Join(dataDir, "news.json")))
}
func (s *core) registerNewsService(m *http.ServeMux, n *newsService) {
	m.HandleFunc("GET /v1/news/settings", s.protected(func(w http.ResponseWriter, r *http.Request) {
		q, e := n.load()
		if e != nil {
			fail(w, 503, "news_storage", "News settings unavailable")
			return
		}
		respond(w, 200, map[string]any{"source": q.Source, "catalog": newsCatalog})
	}))
	m.HandleFunc("PUT /v1/news/settings", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Source *string `json:"source"`
		}
		if !decode(w, r, &q) {
			return
		}
		if q.Source == nil {
			fail(w, 400, "news_source", "Select a curated source or empty to disable")
			return
		}
		if _, ok := newsByID(*q.Source); *q.Source != "" && !ok {
			fail(w, 400, "news_source", "Unknown curated source")
			return
		}
		if e := n.save(newsSelection{*q.Source}); e != nil {
			fail(w, 503, "news_storage", "News setting could not be saved")
			return
		}
		respond(w, 200, newsSelection{*q.Source})
	}))
	m.HandleFunc("POST /v1/news/headlines", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Execute bool `json:"execute"`
		}
		if !decode(w, r, &q) {
			return
		}
		if !q.Execute {
			fail(w, 400, "news_confirmation", "Explicit request required")
			return
		}
		sel, e := n.load()
		if e != nil {
			fail(w, 503, "news_storage", "News settings unavailable")
			return
		}
		src, ok := newsByID(sel.Source)
		if !ok {
			fail(w, 409, "news_unconfigured", "No news source selected")
			return
		}
		select {
		case n.gate <- struct{}{}:
			defer func() { <-n.gate }()
		default:
			fail(w, 429, "news_busy", "A news request is in progress")
			return
		}
		out, e := n.fetch(r.Context(), src)
		if e != nil {
			fail(w, 502, "news_unavailable", "News source unavailable")
			return
		}
		respond(w, 200, out)
	}))
}
func (s *core) newsVoiceCommand(ctx context.Context, m http.Handler, text string, execute bool) (localCommand, bool) {
	switch normalizeCommand(text) {
	case "новости", "расскажи новости", "что в новостях":
	default:
		return localCommand{}, false
	}
	out := localCommand{Intent: "news", Text: "Предпросмотр: основные заголовки из выбранной ленты. Запрос не отправлен."}
	if !execute {
		return out, true
	}
	var n newsResult
	code := turnLocal(ctx, s, m, "POST", "/v1/news/headlines", []byte(`{"execute":true}`), &n)
	if code == 409 {
		out.Text = "Сначала выберите источник новостей в настройках."
		return out, true
	}
	if code != 200 {
		out.Text = "Не удалось загрузить заголовки."
		return out, true
	}
	if len(n.Titles) > 3 {
		n.Titles = n.Titles[:3]
	}
	out.Text = "Заголовки: " + strings.Join(n.Titles, ". ")
	out.Executed = true
	return out, true
}
