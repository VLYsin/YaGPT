package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	yt "github.com/kkdai/youtube/v2"
)

// YouTube Music is an opt-in metadata and stream resolver (ytm-alice approach).
// Search uses the public InnerTube WEB_REMIX endpoint; the stream URL is
// resolved with kkdai/youtube (audio/mp4 AAC) and handed to the paired station,
// which fetches the public googlevideo CDN directly. Core never proxies audio.
const (
	youtubeMusicBase     = "https://music.youtube.com"
	youtubeSearchParams  = "EgWKAQIIAWoMEA4QChADEAQQCRAF"
	youtubeSearchTTL     = 15 * time.Minute
	youtubeStreamTTL     = time.Hour
	youtubeSearchLimit   = 5
	youtubeMaxQueryRunes = 160
)

var youtubeVideoID = regexp.MustCompile("^[A-Za-z0-9_-]{11}$")
var youtubeClockRe = regexp.MustCompile(`^[0-9]{1,2}:[0-9]{2}(:[0-9]{2})?$`)

func youtubeIDOK(s string) bool { return youtubeVideoID.MatchString(s) }

type youtubeItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	Duration int64  `json:"duration_ms,omitempty"`
	URL      string `json:"url"`
}

type youtubeSearchResult struct {
	Provider string        `json:"provider"`
	Query    string        `json:"query"`
	Mode     string        `json:"mode"`
	Items    []youtubeItem `json:"items"`
}

type youtubeCacheEntry struct {
	items []youtubeItem
	until time.Time
}

type youtubeStreamEntry struct {
	url, mime string
	until     time.Time
}

type youtubeService struct {
	client   *http.Client
	base     string
	yt       *yt.Client
	gate     chan struct{}
	mu       sync.Mutex
	cache    map[string]youtubeCacheEntry
	streams  map[string]youtubeStreamEntry
	limited  time.Time
	searchFn func(ctx context.Context, q string) ([]youtubeItem, error)
	streamFn func(ctx context.Context, id string) (string, string, error)
}

func newYouTubeService() *youtubeService {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.MaxIdleConnsPerHost = 1
	tr.IdleConnTimeout = 30 * time.Second
	return &youtubeService{
		client:  &http.Client{Transport: tr, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		base:    envOr("YAGPT_YOUTUBE_MUSIC_URL", youtubeMusicBase),
		yt:      &yt.Client{HTTPClient: &http.Client{Timeout: 25 * time.Second}},
		gate:    make(chan struct{}, 1),
		cache:   map[string]youtubeCacheEntry{},
		streams: map[string]youtubeStreamEntry{},
	}
}

func (m *youtubeService) acquire() (func(), bool) {
	select {
	case m.gate <- struct{}{}:
		return func() { <-m.gate }, true
	default:
		return nil, false
	}
}

func youtubeHostOK(host string) bool {
	h := strings.ToLower(host)
	return h == "googlevideo.com" || strings.HasSuffix(h, ".googlevideo.com")
}

func youtubeValidQuery(q string) bool {
	return utf8.ValidString(q) && q != "" && utf8.RuneCountInString(q) <= youtubeMaxQueryRunes && strings.IndexFunc(q, unicode.IsControl) < 0
}

func validYouTubeAudioURL(raw string) bool {
	if len(raw) == 0 || len(raw) > 4096 {
		return false
	}
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || u.RawQuery == "" || len(u.RawQuery) > 2048 || strings.Contains(u.Path, "..") {
		return false
	}
	if strings.IndexFunc(raw, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return false
	}
	return youtubeHostOK(u.Hostname())
}

func ytClockMS(s string) int64 {
	s = strings.TrimSpace(s)
	if !youtubeClockRe.MatchString(s) {
		return 0
	}
	parts := strings.Split(s, ":")
	var total int64
	for _, p := range parts {
		n, e := strconv.ParseInt(p, 10, 64)
		if e != nil {
			return 0
		}
		total = total*60 + n
	}
	return total * 1000
}

func ytMap(x any, keys ...any) any {
	for _, k := range keys {
		switch key := k.(type) {
		case string:
			m, ok := x.(map[string]any)
			if !ok {
				return nil
			}
			x = m[key]
		case int:
			a, ok := x.([]any)
			if !ok || key < 0 || key >= len(a) {
				return nil
			}
			x = a[key]
		default:
			return nil
		}
	}
	return x
}

func ytStr(x any) string {
	s, _ := x.(string)
	return s
}

func ytText(x any) string {
	switch v := x.(type) {
	case string:
		return v
	case map[string]any:
		if s, ok := v["simpleText"].(string); ok {
			return s
		}
		if runs, ok := v["runs"].([]any); ok {
			var b strings.Builder
			for _, r := range runs {
				b.WriteString(ytStr(ytMap(r, "text")))
			}
			return b.String()
		}
	}
	return ""
}

func ytFlexText(col any) string {
	if r := ytMap(col, "musicResponsiveListItemFlexColumnRenderer"); r != nil {
		return ytText(ytMap(r, "text"))
	}
	return ytText(col)
}

func ytArtists(col any) string {
	r := ytMap(col, "musicResponsiveListItemFlexColumnRenderer")
	var runs []any
	if r != nil {
		runs, _ = ytMap(r, "text", "runs").([]any)
	}
	var linked, plain []string
	for _, run := range runs {
		text := strings.TrimSpace(ytStr(ytMap(run, "text")))
		if text == "" || youtubeClockRe.MatchString(text) || text == "•" || text == "·" || text == "|" || text == "-" {
			continue
		}
		bid := ytStr(ytMap(run, "navigationEndpoint", "browseEndpoint", "browseId"))
		if strings.HasPrefix(bid, "UC") {
			linked = append(linked, text)
		} else if ytMap(run, "navigationEndpoint") == nil {
			plain = append(plain, text)
		}
	}
	if len(linked) > 0 {
		return strings.Join(linked, ", ")
	}
	if len(plain) > 0 {
		return strings.Join(plain, ", ")
	}
	return ytFlexText(col)
}

func ytColRuns(col any) []any {
	r := ytMap(col, "musicResponsiveListItemFlexColumnRenderer")
	if r == nil {
		return nil
	}
	runs, _ := ytMap(r, "text", "runs").([]any)
	return runs
}

func ytDuration(r map[string]any) int64 {
	for _, col := range []any{ytMap(r, "flexColumns", 1), ytMap(r, "flexColumns", 0)} {
		for _, run := range ytColRuns(col) {
			if ms := ytClockMS(ytStr(ytMap(run, "text"))); ms > 0 {
				return ms
			}
		}
	}
	for _, col := range []any{ytMap(r, "fixedColumns", 0)} {
		if ms := ytClockMS(ytFlexText(col)); ms > 0 {
			return ms
		}
	}
	return 0
}

func ytFirstVideoID(x any, depth int) string {
	if depth > 6 {
		return ""
	}
	switch v := x.(type) {
	case map[string]any:
		if id, ok := v["videoId"].(string); ok && youtubeIDOK(id) {
			return id
		}
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if id := ytFirstVideoID(v[k], depth+1); id != "" {
				return id
			}
		}
	case []any:
		for _, z := range v {
			if id := ytFirstVideoID(z, depth+1); id != "" {
				return id
			}
		}
	}
	return ""
}

func parseYouTubeSearchItems(root any, limit int) []youtubeItem {
	items := []youtubeItem{}
	seen := map[string]bool{}
	var walk func(any)
	walk = func(x any) {
		if len(items) >= limit {
			return
		}
		switch v := x.(type) {
		case map[string]any:
			if raw, ok := v["musicResponsiveListItemRenderer"]; ok {
				if r, ok := raw.(map[string]any); ok {
					id := ytStr(ytMap(r, "playlistItemData", "videoId"))
					if !youtubeIDOK(id) {
						id = ytFirstVideoID(ytMap(r, "flexColumns", 0), 0)
					}
					title := strings.TrimSpace(ytFlexText(ytMap(r, "flexColumns", 0)))
					if title == "" {
						title = strings.TrimSpace(ytText(ytMap(r, "title")))
					}
					if youtubeIDOK(id) && title != "" && !seen[id] {
						duration := ytDuration(r)
						if duration <= 2*time.Hour.Milliseconds() {
							seen[id] = true
							items = append(items, youtubeItem{
								ID:       id,
								Title:    cleanMusicText(title),
								Artist:   cleanMusicText(ytArtists(ytMap(r, "flexColumns", 1))),
								Duration: duration,
								URL:      "https://music.youtube.com/watch?v=" + id,
							})
						}
					}
				}
				return
			}
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				walk(v[k])
				if len(items) >= limit {
					return
				}
			}
		case []any:
			for _, z := range v {
				walk(z)
				if len(items) >= limit {
					return
				}
			}
		}
	}
	walk(root)
	return items
}

func (m *youtubeService) search(ctx context.Context, q string) (youtubeSearchResult, int, string) {
	result := youtubeSearchResult{Provider: "youtube", Query: q, Mode: "youtube_music", Items: []youtubeItem{}}
	key := strings.ToLower(strings.TrimSpace(q))
	if m.searchFn != nil {
		items, e := m.searchFn(ctx, q)
		if e != nil {
			return result, 502, "youtube_unavailable"
		}
		result.Items = items
		return result, 200, ""
	}
	release, ok := m.acquire()
	if !ok {
		return result, 429, "youtube_busy"
	}
	defer release()
	m.mu.Lock()
	limited := time.Now().Before(m.limited)
	hit, cached := m.cache[key]
	m.mu.Unlock()
	if limited {
		return result, 429, "youtube_rate_limited"
	}
	if cached && time.Now().Before(hit.until) {
		result.Items = append([]youtubeItem(nil), hit.items...)
		return result, 200, ""
	}
	body, _ := json.Marshal(map[string]any{
		"context": map[string]any{"client": map[string]any{
			"clientName": "WEB_REMIX", "clientVersion": "1." + time.Now().UTC().Format("20060102") + ".01.00", "hl": "ru", "gl": "US",
		}},
		"query":  q,
		"params": youtubeSearchParams,
	})
	req, e := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(m.base, "/")+"/youtubei/v1/search?alt=json", bytes.NewReader(body))
	if e != nil {
		return result, 502, "youtube_request_failed"
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", strings.TrimRight(m.base, "/"))
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, e := m.client.Do(req)
	if e != nil {
		return result, 502, "youtube_unavailable"
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 200:
	case 429:
		m.mu.Lock()
		m.limited = time.Now().Add(time.Minute)
		m.mu.Unlock()
		return result, 429, "youtube_rate_limited"
	default:
		return result, 502, "youtube_provider_error"
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if e != nil || len(raw) > 4<<20 {
		return result, 502, "youtube_invalid_response"
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return result, 502, "youtube_invalid_response"
	}
	items := parseYouTubeSearchItems(doc, youtubeSearchLimit)
	result.Items = items
	if len(items) > 0 {
		m.mu.Lock()
		if len(m.cache) >= 64 {
			m.cache = map[string]youtubeCacheEntry{}
		}
		m.cache[key] = youtubeCacheEntry{items: append([]youtubeItem(nil), items...), until: time.Now().Add(youtubeSearchTTL)}
		m.mu.Unlock()
	}
	return result, 200, ""
}

func (m *youtubeService) streamURL(ctx context.Context, id string) (url, mime string, status int, code string) {
	return m.streamURLMode(ctx, id, false)
}

// streamURLMode resolves an audio/mp4 stream URL. With refresh=true the cached
// URL is discarded and the YouTube player client is recreated (googlevideo can
// reject the tail of an older URL with HTTP 403; Alisa behaves the same way).
func (m *youtubeService) streamURLMode(ctx context.Context, id string, refresh bool) (url, mime string, status int, code string) {
	if !youtubeIDOK(id) {
		return "", "", 400, "invalid_youtube_id"
	}
	if m.streamFn != nil {
		u, mi, e := m.streamFn(ctx, id)
		if e != nil {
			return "", "", 502, "youtube_stream_unavailable"
		}
		return u, mi, 200, ""
	}
	if refresh {
		m.mu.Lock()
		delete(m.streams, id)
		m.mu.Unlock()
		m.yt = &yt.Client{HTTPClient: &http.Client{Timeout: 25 * time.Second}}
	}
	release, ok := m.acquire()
	if !ok {
		return "", "", 429, "youtube_busy"
	}
	defer release()
	m.mu.Lock()
	hit, cached := m.streams[id]
	m.mu.Unlock()
	if cached && time.Now().Before(hit.until) {
		return hit.url, hit.mime, 200, ""
	}
	video, e := m.yt.GetVideoContext(ctx, id)
	if e != nil {
		if ctx.Err() != nil {
			return "", "", 502, "youtube_stream_unavailable"
		}
		return "", "", 502, "youtube_stream_unavailable"
	}
	best := ""
	bestBitrate := -1
	for _, f := range video.Formats.WithAudioChannels() {
		if f.Width != 0 || f.AudioChannels == 0 {
			continue
		}
		// The station has an AAC/MP4 decoder (qt/faad) but no WebM demuxer.
		if !strings.HasPrefix(strings.ToLower(f.MimeType), "audio/mp4") || !validYouTubeAudioURL(f.URL) {
			continue
		}
		if f.Bitrate > bestBitrate {
			best, bestBitrate = f.URL, f.Bitrate
		}
	}
	if best == "" {
		return "", "", 502, "youtube_stream_unavailable"
	}
	m.mu.Lock()
	if len(m.streams) >= 16 {
		m.streams = map[string]youtubeStreamEntry{}
	}
	m.streams[id] = youtubeStreamEntry{url: best, mime: "audio/mp4", until: time.Now().Add(youtubeStreamTTL)}
	m.mu.Unlock()
	return best, "audio/mp4", 200, ""
}

func (s *core) youtubeByVoice(ctx context.Context, query string) (kind, id, title string) {
	if s == nil || s.youtube == nil {
		return "", "", ""
	}
	q := strings.TrimSpace(query)
	if q == "" || !youtubeValidQuery(q) {
		return "", "", ""
	}
	// "включи на ютубе ..." — the explicit source word is not part of the song query.
	lower := strings.ToLower(q)
	for _, prefix := range []string{"на ютубе ", "в ютубе ", "на youtube ", "ютуб ", "youtube "} {
		if strings.HasPrefix(lower, prefix) {
			q = strings.TrimSpace(q[len(prefix):])
			break
		}
	}
	if q == "" {
		return "", "", ""
	}
	res, status, code := s.youtube.search(ctx, q)
	if code != "" || status != 200 || len(res.Items) == 0 {
		return "", "", ""
	}
	item := res.Items[0]
	title = item.Title
	if item.Artist != "" {
		title += " — " + item.Artist
	}
	return "youtube", item.ID, title
}

func (s *core) registerYouTube(mux *http.ServeMux) {
	svc := newYouTubeService()
	s.registerYouTubeWith(mux, svc)
}

func (s *core) registerYouTubeWith(mux *http.ServeMux, svc *youtubeService) {
	s.youtube = svc
	mux.HandleFunc("GET /v1/youtube/status", s.protected(func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]any{"provider": "youtube", "mode": "youtube_music", "configured": true, "search_available": true, "playback": "station_direct_stream"})
	}))
	mux.HandleFunc("POST /v1/youtube/search", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Query string `json:"query"`
		}
		if !decode(w, r, &in) {
			return
		}
		q := strings.TrimSpace(in.Query)
		if !youtubeValidQuery(q) {
			fail(w, 400, "invalid_youtube_query", "Enter 1–160 characters without control characters")
			return
		}
		result, status, code := svc.search(r.Context(), q)
		if code != "" {
			fail(w, status, code, "YouTube Music search unavailable")
			return
		}
		respond(w, 200, result)
	}))
	mux.HandleFunc("GET /v1/youtube/stream/{id}", s.protected(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !youtubeIDOK(id) {
			fail(w, 400, "invalid_youtube_id", "Invalid YouTube video ID")
			return
		}
		u, mime, status, code := svc.streamURLMode(r.Context(), id, r.URL.Query().Get("refresh") == "1")
		if code != "" {
			fail(w, status, code, "YouTube stream is not available for this video")
			return
		}
		respond(w, 200, map[string]any{"id": id, "url": u, "mime": mime, "provider": "youtube"})
	}))
}
