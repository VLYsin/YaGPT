package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

// SoundCloud is an opt-in metadata and stream resolver for the official API.
// The server never downloads, buffers or proxies audio: the paired station
// fetches the resolved public CDN stream directly.
const soundCloudAPI = "https://api.soundcloud.com"

var soundCloudTrackID = regexp.MustCompile("^[0-9]{1,20}$")
var soundCloudClientID = regexp.MustCompile("^[A-Za-z0-9_-]{8,128}$")
var soundCloudToken = regexp.MustCompile("^[A-Za-z0-9._~-]{8,512}$")

type soundCloudSecret struct {
	ClientID    string `json:"client_id"`
	AccessToken string `json:"access_token,omitempty"`
}

type soundCloudItem struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	Duration   int64  `json:"duration_ms,omitempty"`
	URL        string `json:"url"`
	Streamable bool   `json:"streamable"`
}

type soundCloudSearchResult struct {
	Provider string           `json:"provider"`
	Query    string           `json:"query"`
	Mode     string           `json:"mode"`
	Items    []soundCloudItem `json:"items"`
}

type soundCloudService struct {
	keyPath   string
	client    *http.Client
	base      string
	allowHost func(string) bool
	gate      chan struct{}
}

func soundCloudIDOK(s string) bool { return soundCloudTrackID.MatchString(s) }

func newSoundCloudService(keyPath string) *soundCloudService {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.MaxIdleConnsPerHost = 1
	tr.IdleConnTimeout = 30 * time.Second
	return &soundCloudService{
		keyPath:   keyPath,
		client:    &http.Client{Transport: tr, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		base:      envOr("YAGPT_SOUNDCLOUD_API", soundCloudAPI),
		allowHost: soundCloudHostOK,
		gate:      make(chan struct{}, 1),
	}
}

func soundCloudHostOK(host string) bool {
	h := strings.ToLower(host)
	for _, suffix := range []string{".sndcdn.com", ".soundcloud.com"} {
		if h == strings.TrimPrefix(suffix, ".") || strings.HasSuffix(h, suffix) {
			return true
		}
	}
	return false
}

func readSoundCloudSecret(path string) (soundCloudSecret, error) {
	var s soundCloudSecret
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(e, os.ErrNotExist) {
		return s, nil
	}
	if e != nil {
		return s, errors.New("invalid SoundCloud credentials")
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 4096 {
		return s, errors.New("invalid SoundCloud credentials")
	}
	raw, e := io.ReadAll(io.LimitReader(f, 4097))
	if e != nil || len(raw) > 4096 {
		return s, errors.New("invalid SoundCloud credentials")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&s) != nil || d.Decode(new(any)) != io.EOF {
		return s, errors.New("invalid SoundCloud credentials")
	}
	if s.ClientID == "" && s.AccessToken == "" {
		return soundCloudSecret{}, nil
	}
	if s.ClientID != "" && !soundCloudClientID.MatchString(s.ClientID) || s.AccessToken != "" && !soundCloudToken.MatchString(s.AccessToken) {
		return s, errors.New("invalid SoundCloud credentials")
	}
	return s, nil
}

func soundCloudValidQuery(q string) bool {
	return utf8.ValidString(q) && q != "" && utf8.RuneCountInString(q) <= 160 && strings.IndexFunc(q, unicode.IsControl) < 0
}

func (m *soundCloudService) request(ctx context.Context, secret soundCloudSecret, path string, query url.Values) (*http.Response, error) {
	if secret.ClientID != "" {
		query.Set("client_id", secret.ClientID)
	}
	u := strings.TrimRight(m.base, "/") + path + "?" + query.Encode()
	req, e := http.NewRequestWithContext(ctx, "GET", u, nil)
	if e != nil {
		return nil, errors.New("soundcloud_request_failed")
	}
	req.Header.Set("Accept", "application/json")
	if secret.AccessToken != "" {
		req.Header.Set("Authorization", "Bearer "+secret.AccessToken)
	}
	res, e := m.client.Do(req)
	if e != nil {
		return nil, errors.New("soundcloud_unavailable")
	}
	return res, nil
}

func (m *soundCloudService) acquire() (func(), bool) {
	select {
	case m.gate <- struct{}{}:
		return func() { <-m.gate }, true
	default:
		return nil, false
	}
}

type soundCloudRawTrack struct {
	ID         int64  `json:"id"`
	Title      string `json:"title"`
	Duration   int64  `json:"duration"`
	Permalink  string `json:"permalink_url"`
	Streamable *bool  `json:"streamable"`
	Access     string `json:"access"`
	User       struct {
		Username string `json:"username"`
	} `json:"user"`
}

func (m *soundCloudService) search(ctx context.Context, secret soundCloudSecret, q string) (soundCloudSearchResult, int, string) {
	result := soundCloudSearchResult{Provider: "soundcloud", Query: q, Mode: "official_api", Items: []soundCloudItem{}}
	release, ok := m.acquire()
	if !ok {
		return result, 429, "soundcloud_busy"
	}
	defer release()
	res, e := m.request(ctx, secret, "/tracks", url.Values{"q": {q}, "limit": {"5"}, "linked_partitioning": {"0"}})
	if e != nil {
		return result, 502, "soundcloud_unavailable"
	}
	defer res.Body.Close()
	if res.StatusCode == 401 || res.StatusCode == 403 {
		return result, 502, "soundcloud_auth_error"
	}
	if res.StatusCode == 429 {
		return result, 429, "soundcloud_rate_limited"
	}
	if res.StatusCode != 200 {
		return result, 502, "soundcloud_provider_error"
	}
	raw, e := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if e != nil || len(raw) > 1<<20 {
		return result, 502, "soundcloud_invalid_response"
	}
	var tracks []soundCloudRawTrack
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		e = json.Unmarshal(trimmed, &tracks)
	} else {
		var page struct {
			Collection []soundCloudRawTrack `json:"collection"`
		}
		if e = json.Unmarshal(trimmed, &page); e == nil {
			tracks = page.Collection
		}
	}
	if e != nil {
		return result, 502, "soundcloud_invalid_response"
	}
	seen := map[string]bool{}
	for _, t := range tracks {
		id := strconv.FormatInt(t.ID, 10)
		if t.ID <= 0 || !soundCloudIDOK(id) || seen[id] || strings.TrimSpace(t.Title) == "" {
			continue
		}
		if t.Streamable != nil && !*t.Streamable || t.Access == "blocked" {
			continue
		}
		seen[id] = true
		item := soundCloudItem{ID: id, Title: cleanMusicText(t.Title), Artist: cleanMusicText(t.User.Username), Duration: t.Duration, URL: safeSoundCloudPermalink(t.Permalink), Streamable: true}
		result.Items = append(result.Items, item)
		if len(result.Items) == 5 {
			break
		}
	}
	return result, 200, ""
}

func cleanMusicText(s string) string {
	s = strings.TrimSpace(s)
	if len([]rune(s)) > 200 {
		s = string([]rune(s)[:200])
	}
	return s
}

func safeSoundCloudPermalink(s string) string {
	u, e := url.Parse(s)
	if e != nil || u.Scheme != "https" || u.Host != "soundcloud.com" && !strings.HasSuffix(strings.ToLower(u.Host), ".soundcloud.com") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "https://soundcloud.com"
	}
	return u.String()
}

func (m *soundCloudService) streamURL(ctx context.Context, secret soundCloudSecret, id string) (string, int, string) {
	if !soundCloudIDOK(id) {
		return "", 400, "invalid_soundcloud_id"
	}
	release, ok := m.acquire()
	if !ok {
		return "", 429, "soundcloud_busy"
	}
	defer release()
	// Documented API resource: /tracks/{id}/streams returns progressive MP3
	// URLs for streamable tracks. Only full progressive MP3 is accepted; HLS,
	// previews and unknown encodings are never handed to the station.
	res, e := m.request(ctx, secret, "/tracks/"+id+"/streams", url.Values{})
	if e == nil {
		if res.StatusCode == 200 {
			raw, re := io.ReadAll(io.LimitReader(res.Body, 128<<10))
			res.Body.Close()
			if re == nil && len(raw) <= 128<<10 {
				var streams struct {
					HTTPMP3128  string `json:"http_mp3_128_url"`
					HTTPMP364   string `json:"http_mp3_64_url"`
					Progressive struct {
						URL string `json:"url"`
					} `json:"progressive"`
				}
				if json.Unmarshal(raw, &streams) == nil {
					for _, rawURL := range []string{streams.HTTPMP3128, streams.HTTPMP364, streams.Progressive.URL} {
						if rawURL != "" && m.validStreamURL(rawURL) {
							return rawURL, 200, ""
						}
					}
				}
			}
		} else {
			res.Body.Close()
		}
	}
	// Fallback to the documented stream resource; an allowed redirect target
	// is a direct public CDN URL. No redirects are followed here.
	res, e = m.request(ctx, secret, "/tracks/"+id+"/stream", url.Values{})
	if e != nil {
		return "", 502, "soundcloud_unavailable"
	}
	defer res.Body.Close()
	if res.StatusCode == 302 || res.StatusCode == 301 || res.StatusCode == 303 || res.StatusCode == 307 {
		loc := res.Header.Get("Location")
		if loc != "" && m.validStreamURL(loc) {
			return loc, 200, ""
		}
		return "", 502, "soundcloud_stream_unavailable"
	}
	switch res.StatusCode {
	case 401, 403:
		return "", 502, "soundcloud_stream_forbidden"
	case 404:
		return "", 404, "soundcloud_track_not_found"
	case 429:
		return "", 429, "soundcloud_rate_limited"
	default:
		return "", 502, "soundcloud_stream_unavailable"
	}
}

func (m *soundCloudService) validStreamURL(raw string) bool {
	if len(raw) == 0 || len(raw) > 4096 {
		return false
	}
	u, e := url.ParseRequestURI(raw)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || len(u.RawQuery) > 2048 {
		return false
	}
	if strings.IndexFunc(raw, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return false
	}
	return m.allowHost(u.Hostname())
}

func (s *core) registerSoundCloud(mux *http.ServeMux) {
	svc := newSoundCloudService(filepath.Join(dataDir, "secrets", "soundcloud.json"))
	s.soundcloud = svc
	s.registerSoundCloudWith(mux, svc)
}

func (s *core) registerSoundCloudWith(mux *http.ServeMux, svc *soundCloudService) {
	s.soundcloud = svc
	mux.HandleFunc("GET /v1/soundcloud/status", s.protected(func(w http.ResponseWriter, r *http.Request) {
		secret, e := readSoundCloudSecret(svc.keyPath)
		if e != nil {
			fail(w, 503, "soundcloud_key_invalid", "Check permissions and contents of state/secrets/soundcloud.json")
			return
		}
		configured := secret.ClientID != "" || secret.AccessToken != ""
		mode := "unconfigured"
		if configured {
			mode = "official_api"
		}
		respond(w, 200, map[string]any{"provider": "soundcloud", "mode": mode, "configured": configured, "search_available": configured, "playback": "station_direct_stream"})
	}))
	mux.HandleFunc("POST /v1/soundcloud/search", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Query string `json:"query"`
		}
		if !decode(w, r, &in) {
			return
		}
		q := strings.TrimSpace(in.Query)
		if !soundCloudValidQuery(q) {
			fail(w, 400, "invalid_soundcloud_query", "Enter 1–160 characters without control characters")
			return
		}
		secret, e := readSoundCloudSecret(svc.keyPath)
		if e != nil {
			fail(w, 503, "soundcloud_key_invalid", "Check permissions and contents of state/secrets/soundcloud.json")
			return
		}
		if secret.ClientID == "" && secret.AccessToken == "" {
			fail(w, 409, "soundcloud_not_configured", "SoundCloud API credentials are not configured")
			return
		}
		result, status, code := svc.search(r.Context(), secret, q)
		if code != "" {
			fail(w, status, code, "SoundCloud search unavailable; check credentials and service status")
			return
		}
		respond(w, 200, result)
	}))
	mux.HandleFunc("GET /v1/soundcloud/stream/{id}", s.protected(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !soundCloudIDOK(id) {
			fail(w, 400, "invalid_soundcloud_id", "Invalid SoundCloud track ID")
			return
		}
		secret, e := readSoundCloudSecret(svc.keyPath)
		if e != nil {
			fail(w, 503, "soundcloud_key_invalid", "Check permissions and contents of state/secrets/soundcloud.json")
			return
		}
		if secret.ClientID == "" && secret.AccessToken == "" {
			fail(w, 409, "soundcloud_not_configured", "SoundCloud API credentials are not configured")
			return
		}
		stream, status, code := svc.streamURL(r.Context(), secret, id)
		if code != "" {
			fail(w, status, code, "SoundCloud stream is not available for this track")
			return
		}
		respond(w, 200, map[string]any{"id": id, "url": stream, "provider": "soundcloud"})
	}))
}
