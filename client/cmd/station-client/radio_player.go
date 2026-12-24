package main

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Approved station metadata comes only from the pinned Core. The public media
// stream has a distinct transport and never receives Core credentials.
type stationRadio struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	URL    string `json:"url"`
	Volume int    `json:"-"`
}

var stationRadioID = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,47}$")
var stationRadioURL = regexp.MustCompile("^https://[a-zA-Z0-9./:_~-]+$")
var stationRadioHostPart = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
var stationRadioTLD = regexp.MustCompile("^[a-z]{2,63}$")

func stationRadioOrigin(s string) (string, error) {
	bad := errors.New("invalid public radio URL")
	if len(s) > 1024 || !stationRadioURL.MatchString(s) {
		return "", bad
	}
	u, e := url.ParseRequestURI(s)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Host == "" || (u.Host != u.Hostname() && u.Host != u.Hostname()+":443") {
		return "", bad
	}
	h := strings.ToLower(u.Hostname())
	parts := strings.Split(h, ".")
	if len(h) > 253 || len(parts) < 2 || !stationRadioTLD.MatchString(parts[len(parts)-1]) {
		return "", bad
	}
	for _, part := range parts {
		if !stationRadioHostPart.MatchString(part) {
			return "", bad
		}
	}
	switch parts[len(parts)-1] {
	case "localhost", "local", "internal", "lan", "home", "arpa", "onion":
		return "", bad
	}
	for _, platform := range []string{"youtube.com", "youtu.be", "googlevideo.com", "youtube-nocookie.com"} {
		if h == platform || strings.HasSuffix(h, "."+platform) {
			return "", bad
		}
	}
	return h, nil
}
func (c *client) fetchRadio(ctx context.Context, id string) (stationRadio, error) {
	var s stationRadio
	if !stationRadioID.MatchString(id) {
		return s, errors.New("invalid radio ID")
	}
	if e := c.json(ctx, "GET", "/radio/"+id, nil, &s); e != nil {
		return s, e
	}
	if s.ID != id {
		return s, errors.New("radio ID mismatch")
	}
	_, e := stationRadioOrigin(s.URL)
	return s, e
}

var notPublicV4 = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
}

func radioPublicV4(ip netip.Addr) bool {
	if !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, p := range notPublicV4 {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

type radioConn struct{ net.Conn }

func (c radioConn) Read(p []byte) (int, error) {
	if e := c.SetReadDeadline(time.Now().Add(15 * time.Second)); e != nil {
		return 0, e
	}
	return c.Conn.Read(p)
}
func radioHTTP(host string) *http.Client {
	t := &http.Transport{DisableKeepAlives: true, DisableCompression: true, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 6 * time.Second, MaxResponseHeaderBytes: 16 << 10, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		h, p, e := net.SplitHostPort(addr)
		if e != nil || !strings.EqualFold(h, host) || p != "443" {
			return nil, errors.New("unexpected radio destination")
		}
		ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
		defer cancel()
		ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
		if e != nil || len(ips) == 0 {
			return nil, errors.New("radio address unavailable")
		}
		for _, ip := range ips {
			if !radioPublicV4(ip.Unmap()) {
				return nil, errors.New("nonpublic radio address")
			}
		}
		// No second hostname lookup between validation and connect.
		for i, ip := range ips {
			if i >= 3 {
				break
			}
			d := net.Dialer{Timeout: 2 * time.Second}
			c, e := d.DialContext(ctx, "tcp4", net.JoinHostPort(ip.Unmap().String(), "443"))
			if e == nil {
				return radioConn{c}, nil
			}
		}
		return nil, errors.New("radio unavailable")
	}
	return &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func openRadio(ctx context.Context, h *http.Client, rawURL string) (io.ReadCloser, error) {
	q, e := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if e != nil {
		return nil, e
	}
	q.Header.Set("Accept", "audio/mpeg")
	q.Header.Set("Accept-Encoding", "identity")
	q.Header.Set("Icy-MetaData", "0")
	resp, e := h.Do(q)
	if e != nil {
		return nil, errors.New("unable to open radio stream")
	}
	ct, _, e := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != 200 || e != nil || ct != "audio/mpeg" || resp.Header.Get("Icy-MetaInt") != "" || resp.Header.Get("Content-Encoding") != "" {
		resp.Body.Close()
		return nil, errors.New("only direct MP3 audio supported")
	}
	return resp.Body, nil
}
func startStationRadio(ctx context.Context, s *stationRadio) (func() error, error) {
	host, e := stationRadioOrigin(s.URL)
	if e != nil {
		return nil, e
	}
	body, e := openRadio(ctx, radioHTTP(host), s.URL)
	if e != nil {
		return nil, e
	}
	// No URI, playlist parser, shell, or command fragment derived from media.
	// Startup confirms the owned decoder remains alive, not audible output.
	pipe := gstMusicPipeline(s.Volume)
	cmd := exec.CommandContext(ctx, "/system/vendor/quasar/maind", "--gst-launch", pipe)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LD_LIBRARY_PATH=/system/vendor/quasar:/system/vendor/quasar/libs", "GST_PLUGIN_PATH=/system/vendor/quasar/libs"}
	cmd.Stdin = io.LimitReader(body, 256<<20)
	if e = cmd.Start(); e != nil {
		body.Close()
		return nil, e
	}
	done := make(chan error, 1)
	// Stop the network reader on cancellation and decoder early-exit, before
	// os/exec waits for its stdin-copy goroutine. Bound Wait on broken streams.
	cmd.WaitDelay = 2 * time.Second
	go func() { defer body.Close(); done <- cmd.Wait() }()
	timer := time.NewTimer(300 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-done:
		return nil, errors.New("radio decoder stopped during startup")
	case <-ctx.Done():
		body.Close()
		<-done
		return nil, ctx.Err()
	case <-timer.C:
		return func() error { return <-done }, nil
	}
}
