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
	"strings"
	"time"
)

// SoundCloud track descriptors come only from the pinned Core. The station
// still validates the URL independently, verifies TLS and dials a vetted public
// IPv4 address without forwarding Core credentials to the CDN.
type stationStream struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Volume int    `json:"-"`
}

var stationStreamID = regexp.MustCompile("^[0-9]{1,20}$")
var stationStreamPath = regexp.MustCompile("^/[A-Za-z0-9._~/-]+$")
var stationStreamQuery = regexp.MustCompile("^[A-Za-z0-9._~%&=+/-]+$")

func soundCloudIDOK(s string) bool { return stationStreamID.MatchString(s) }

func stationStreamOrigin(s string) (string, error) {
	bad := errors.New("invalid SoundCloud stream URL")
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
	for _, suffix := range []string{".sndcdn.com", ".soundcloud.com"} {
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

func openSoundCloudStream(ctx context.Context, h *http.Client, rawURL string) (io.ReadCloser, error) {
	q, e := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if e != nil {
		return nil, e
	}
	q.Header.Set("Accept", "audio/mpeg")
	q.Header.Set("Accept-Encoding", "identity")
	q.Header.Set("Icy-MetaData", "0")
	resp, e := h.Do(q)
	if e != nil {
		return nil, errors.New("unable to open SoundCloud stream")
	}
	ct, _, e := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != 200 || e != nil || ct != "audio/mpeg" || resp.Header.Get("Icy-MetaInt") != "" || resp.Header.Get("Content-Encoding") != "" {
		resp.Body.Close()
		return nil, errors.New("only direct MP3 audio supported")
	}
	return resp.Body, nil
}

func startStationStream(ctx context.Context, s *stationStream) (func() error, error) {
	host, e := stationStreamOrigin(s.URL)
	if e != nil {
		return nil, e
	}
	body, e := openSoundCloudStream(ctx, radioHTTP(host), s.URL)
	if e != nil {
		return nil, e
	}
	pipe := gstMusicPipeline(s.Volume)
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
