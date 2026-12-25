package main

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// SoundCloud track descriptors come only from the pinned Core. The station
// still validates the URL independently, verifies TLS and dials a vetted public
// IPv4 address without forwarding Core credentials to the CDN.
type stationStream struct {
	ID      string                                           `json:"id"`
	URL     string                                           `json:"url"`
	Mime    string                                           `json:"mime,omitempty"`
	Volume  int                                              `json:"-"`
	Refresh func(ctx context.Context) (stationStream, error) `json:"-"`
}

var stationStreamID = regexp.MustCompile("^[0-9]{1,20}$")
var stationStreamPath = regexp.MustCompile("^/[A-Za-z0-9._~/-]+$")
var stationStreamQuery = regexp.MustCompile("^[A-Za-z0-9._~%&=+/,:-]+$")
var youtubeVideoID = regexp.MustCompile("^[A-Za-z0-9_-]{11}$")

func youtubeIDOK(s string) bool { return youtubeVideoID.MatchString(s) }

func soundCloudIDOK(s string) bool { return stationStreamID.MatchString(s) }

func stationStreamOrigin(s string) (string, error) {
	bad := errors.New("invalid audio stream URL")
	if len(s) > 4096 || len(s) == 0 || strings.IndexFunc(s, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return "", bad
	}
	u, e := url.ParseRequestURI(s)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return "", bad
	}
	h := strings.ToLower(u.Hostname())
	if u.Host != h && u.Host != h+":443" || len(h) > 253 || !stationStreamPath.MatchString(u.Path) || strings.Contains(u.Path, "..") {
		return "", bad
	}
	if u.RawQuery == "" {
		return "", bad
	}
	if len(u.RawQuery) > 2048 || (u.RawQuery != "" && !stationStreamQuery.MatchString(u.RawQuery)) {
		return "", bad
	}
	parts := strings.Split(h, ".")
	if len(parts) < 2 || !stationRadioTLD.MatchString(parts[len(parts)-1]) {
		return "", bad
	}
	for _, p := range parts {
		if !stationRadioHostPart.MatchString(p) {
			return "", bad
		}
	}
	switch parts[len(parts)-1] {
	case "localhost", "local", "internal", "lan", "home", "arpa", "onion":
		return "", bad
	}
	allowed := false
	for _, suffix := range []string{".sndcdn.com", ".soundcloud.com", ".googlevideo.com"} {
		if h == strings.TrimPrefix(suffix, ".") || strings.HasSuffix(h, suffix) {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", bad
	}
	return h, nil
}

func openStationStream(ctx context.Context, h *http.Client, rawURL, wantMIME string) (io.ReadCloser, error) {
	q, e := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if e != nil {
		return nil, e
	}
	q.Header.Set("Accept", wantMIME)
	q.Header.Set("Accept-Encoding", "identity")
	q.Header.Set("Icy-MetaData", "0")
	resp, e := h.Do(q)
	if e != nil {
		return nil, errors.New("unable to open audio stream")
	}
	ct, _, e := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != 200 || e != nil || ct != wantMIME || resp.Header.Get("Icy-MetaInt") != "" || resp.Header.Get("Content-Encoding") != "" {
		resp.Body.Close()
		return nil, errors.New("unsupported audio stream response")
	}
	return resp.Body, nil
}

func openSoundCloudStream(ctx context.Context, h *http.Client, rawURL string) (io.ReadCloser, error) {
	return openStationStream(ctx, h, rawURL, "audio/mpeg")
}

const youtubeRangeChunk = 1 << 20 // googlevideo rejects larger ranges and full GETs

var contentRangeRe = regexp.MustCompile(`^bytes ([0-9]+)-([0-9]+)/([0-9]+)$`)

// youtubeStreamSource describes where to fetch the stream and how to renew a
// googlevideo URL that started rejecting ranges (HTTP 403).
type youtubeStreamSource struct {
	URL     string
	Client  func(rawURL string) (*http.Client, error)
	Refresh func(ctx context.Context) (string, error)
}

// rangeStream downloads a googlevideo track as sequential bounded Range requests.
type rangeStream struct {
	ctx       context.Context
	src       youtubeStreamSource
	client    *http.Client
	next      int64
	total     int64
	body      io.ReadCloser
	done      bool
	refreshes int
}

func openYouTubeStream(ctx context.Context, src youtubeStreamSource) (io.ReadCloser, error) {
	r := &rangeStream{ctx: ctx, src: src}
	if e := r.openNext(); e != nil {
		return nil, e
	}
	return r, nil
}

func (r *rangeStream) openNext() error {
	if r.done {
		return io.EOF
	}
	for attempt := 0; ; attempt++ {
		if r.client == nil {
			c, e := r.src.Client(r.src.URL)
			if e != nil {
				return e
			}
			r.client = c
		}
		end := r.next + youtubeRangeChunk - 1
		if r.total > 0 && end >= r.total {
			end = r.total - 1
		}
		req, e := http.NewRequestWithContext(r.ctx, "GET", r.src.URL, nil)
		if e != nil {
			return e
		}
		req.Header.Set("Range", "bytes="+strconv.FormatInt(r.next, 10)+"-"+strconv.FormatInt(end, 10))
		req.Header.Set("Accept", "audio/mp4")
		req.Header.Set("Accept-Encoding", "identity")
		req.Header.Set("Icy-MetaData", "0")
		resp, e := r.client.Do(req)
		if e != nil {
			if attempt < 2 {
				continue
			}
			return errors.New("unable to open YouTube stream")
		}
		if resp.StatusCode != http.StatusPartialContent {
			status := resp.StatusCode
			resp.Body.Close()
			if status == http.StatusForbidden && attempt < 2 && r.src.Refresh != nil {
				fresh, e := r.src.Refresh(r.ctx)
				if e != nil {
					return errors.New("YouTube stream URL refresh failed")
				}
				c, e := r.src.Client(fresh)
				if e != nil {
					return e
				}
				r.src.URL = fresh
				r.client = c
				r.refreshes++
				continue
			}
			return errors.New("YouTube stream range rejected")
		}
		m := contentRangeRe.FindStringSubmatch(resp.Header.Get("Content-Range"))
		if m == nil {
			resp.Body.Close()
			return errors.New("invalid YouTube content range")
		}
		start, e1 := strconv.ParseInt(m[1], 10, 64)
		finish, e2 := strconv.ParseInt(m[2], 10, 64)
		total, e3 := strconv.ParseInt(m[3], 10, 64)
		if e1 != nil || e2 != nil || e3 != nil || start != r.next || finish < start || finish > end || total <= finish {
			resp.Body.Close()
			return errors.New("unexpected YouTube content range")
		}
		r.total = total
		r.body = resp.Body
		return nil
	}
}

func (r *rangeStream) Read(p []byte) (int, error) {
	for {
		if r.done {
			return 0, io.EOF
		}
		if r.body == nil {
			if e := r.openNext(); e != nil {
				if e == io.EOF {
					return 0, io.EOF
				}
				return 0, e
			}
		}
		n, e := r.body.Read(p)
		if n > 0 {
			r.next += int64(n)
			if r.next >= r.total {
				r.body.Close()
				r.body = nil
				r.done = true
			}
			return n, nil
		}
		r.body.Close()
		r.body = nil
		if e == io.EOF || e == nil {
			if r.next >= r.total {
				r.done = true
				return 0, io.EOF
			}
			continue
		}
		return 0, e
	}
}

func (r *rangeStream) Close() error {
	if r.body != nil {
		e := r.body.Close()
		r.body = nil
		return e
	}
	return nil
}

func startStationStream(ctx context.Context, s *stationStream) (func() error, error) {
	host, e := stationStreamOrigin(s.URL)
	if e != nil {
		return nil, e
	}
	mimeType := strings.TrimSpace(s.Mime)
	if mimeType == "" {
		mimeType = "audio/mpeg"
	}
	var body io.ReadCloser
	switch mimeType {
	case "audio/mpeg":
		body, e = openSoundCloudStream(ctx, radioHTTP(host), s.URL)
	case "audio/mp4":
		refresh := s.Refresh
		body, e = openYouTubeStream(ctx, youtubeStreamSource{
			URL: s.URL,
			Client: func(raw string) (*http.Client, error) {
				h, err := stationStreamOrigin(raw)
				if err != nil {
					return nil, err
				}
				return radioHTTP(h), nil
			},
			Refresh: func(c context.Context) (string, error) {
				if refresh == nil {
					return "", errors.New("YouTube URL refresh unavailable")
				}
				fresh, err := refresh(c)
				if err != nil {
					return "", err
				}
				return fresh.URL, nil
			},
		})
	default:
		return nil, errors.New("unsupported stream type")
	}
	if e != nil {
		return nil, e
	}
	pipe := gstMusicPipelineFor(mimeType, s.Volume)
	cmd := exec.CommandContext(ctx, "/system/vendor/quasar/maind", "--gst-launch", pipe)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LD_LIBRARY_PATH=/system/vendor/quasar:/system/vendor/quasar/libs", "GST_PLUGIN_PATH=/system/vendor/quasar/libs"}
	cmd.Stdin = io.LimitReader(body, 256<<20)
	if e = cmd.Start(); e != nil {
		body.Close()
		return nil, e
	}
	done := make(chan error, 1)
	cmd.WaitDelay = 2 * time.Second
	go func() { defer body.Close(); done <- cmd.Wait() }()
	timer := time.NewTimer(300 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-done:
		return nil, errors.New("SoundCloud decoder stopped during startup")
	case <-ctx.Done():
		body.Close()
		<-done
		return nil, ctx.Err()
	case <-timer.C:
		return func() error { return <-done }, nil
	}
}
