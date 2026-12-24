package main

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

// Music is deliberately a navigation/metadata adapter, never a media proxy.
const musicOrigin = "https://music.youtube.com"
const musicAPI = "https://youtube.googleapis.com/youtube/v3/search"

var musicVideoID = regexp.MustCompile(`^[a-zA-Z0-9_-]{11}$`)

type musicItem struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Artist string `json:"artist"` // YouTube channel, not verified performer credit.
	URL    string `json:"url"`
}
type musicSearchResult struct {
	Query     string      `json:"query"`
	SearchURL string      `json:"search_url"`
	Items     []musicItem `json:"items"`
	Mode      string      `json:"mode"`
}
type musicService struct {
	keyPath string
	client  *http.Client
	gate    chan struct{}
}

func newMusicService(keyPath string) *musicService {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.MaxIdleConnsPerHost = 1
	tr.IdleConnTimeout = 30 * time.Second
	return &musicService{keyPath: keyPath, client: &http.Client{Transport: tr, Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, gate: make(chan struct{}, 1)}
}
func readMusicKey(path string) (string, error) {
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(e, os.ErrNotExist) {
		return "", nil
	}
	if e != nil {
		return "", errors.New("invalid music key")
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 1024 {
		return "", errors.New("invalid music key")
	}
	raw, e := io.ReadAll(io.LimitReader(f, 1025))
	key := strings.TrimSpace(string(raw))
	if e != nil || len(raw) > 1024 || key == "" || strings.IndexFunc(key, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return "", errors.New("invalid music key")
	}
	return key, nil
}
func validMusicQuery(q string) bool {
	return utf8.ValidString(q) && q != "" && utf8.RuneCountInString(q) <= 160 && strings.IndexFunc(q, unicode.IsControl) < 0
}
func musicWatchURL(id string) string { return musicOrigin + "/watch?" + url.Values{"v": {id}}.Encode() }
func (m *musicService) search(ctx context.Context, key, q string) (musicSearchResult, int, string) {
	result := musicSearchResult{Query: q, SearchURL: musicOrigin + "/search?" + url.Values{"q": {q}}.Encode(), Items: []musicItem{}, Mode: "links"}
	if key == "" {
		return result, 200, ""
	}
	result.Mode = "youtube_data_api"
	select {
	case m.gate <- struct{}{}:
		defer func() { <-m.gate }()
	default:
		return result, 429, "music_busy"
	}
	query := url.Values{"part": {"snippet"}, "q": {q}, "maxResults": {"5"}, "type": {"video"}, "videoCategoryId": {"10"}, "fields": {"items(id/videoId,snippet/title,snippet/channelTitle)"}}
	req, e := http.NewRequestWithContext(ctx, "GET", musicAPI+"?"+query.Encode(), nil)
	if e != nil {
		return result, 502, "music_unavailable"
	}
	req.Header.Set("X-Goog-Api-Key", key)
	req.Header.Set("Accept", "application/json")
	res, e := m.client.Do(req)
	if e != nil {
		return result, 502, "music_unavailable"
	}
	defer res.Body.Close()
	if res.StatusCode == 403 {
		raw, err := readLimited(res.Body, 8192)
		var v struct {
			Error struct{ Errors []struct{ Reason string } }
		}
		if err == nil && json.Unmarshal(raw, &v) == nil {
			for _, item := range v.Error.Errors {
				switch item.Reason {
				case "quotaExceeded", "rateLimitExceeded", "userRateLimitExceeded", "dailyLimitExceeded":
					return result, 429, "music_quota"
				}
			}
		}
		return result, 502, "music_provider_error"
	}
	if res.StatusCode == 429 {
		return result, 429, "music_quota"
	}
	if res.StatusCode != 200 {
		return result, 502, "music_provider_error"
	}
	raw, e := io.ReadAll(io.LimitReader(res.Body, 65537))
	var payload struct {
		Items []struct {
			ID      struct{ VideoID string }
			Snippet struct{ Title, ChannelTitle string }
		}
	}
	if e != nil || len(raw) > 65536 || json.Unmarshal(raw, &payload) != nil || payload.Items == nil {
		return result, 502, "music_invalid_response"
	}
	seen := map[string]bool{}
	for _, v := range payload.Items {
		id := v.ID.VideoID
		if !musicVideoID.MatchString(id) || seen[id] || v.Snippet.Title == "" {
			continue
		}
		seen[id] = true
		result.Items = append(result.Items, musicItem{ID: id, Title: html.UnescapeString(v.Snippet.Title), Artist: html.UnescapeString(v.Snippet.ChannelTitle), URL: musicWatchURL(id)})
		if len(result.Items) == 5 {
			break
		}
	}
	return result, 200, ""
}
func (s *core) registerMusic(mux *http.ServeMux) {
	s.registerMusicService(mux, newMusicService(filepath.Join(dataDir, "secrets", "youtube-data.key")))
}
func (s *core) registerMusicService(mux *http.ServeMux, m *musicService) {
	mux.HandleFunc("GET /v1/music/status", s.protected(func(w http.ResponseWriter, r *http.Request) {
		key, e := readMusicKey(m.keyPath)
		if e != nil {
			fail(w, 503, "music_key_invalid", "Check permissions and contents of the configured music key file")
			return
		}
		mode := "links"
		if key != "" {
			mode = "youtube_data_api"
		}
		respond(w, 200, map[string]any{"provider": "youtube_music", "mode": mode, "search_available": key != "", "playback": "official_web_player"})
	}))
	mux.HandleFunc("POST /v1/music/search", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Query string `json:"query"`
		}
		if !decode(w, r, &in) {
			return
		}
		q := strings.TrimSpace(in.Query)
		if !validMusicQuery(q) {
			fail(w, 400, "invalid_music_query", "Enter 1–160 characters without control characters")
			return
		}
		key, e := readMusicKey(m.keyPath)
		if e != nil {
			fail(w, 503, "music_key_invalid", "Check permissions and contents of the configured music key file")
			return
		}
		result, status, code := m.search(r.Context(), key, q)
		if code != "" {
			fail(w, status, code, "YouTube search unavailable; check service status or quota")
			return
		}
		respond(w, 200, result)
	}))
	mux.HandleFunc("POST /v1/music/open", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			VideoID string `json:"video_id"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !musicVideoID.MatchString(in.VideoID) {
			fail(w, 400, "invalid_video_id", "Expected an 11-character YouTube video ID")
			return
		}
		respond(w, 200, map[string]string{"url": musicWatchURL(in.VideoID)})
	}))
}
