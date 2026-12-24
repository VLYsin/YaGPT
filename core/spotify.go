package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Optional official Soloist local controller. Never starts the player, receives
// audio, imports credentials, changes the active Connect device implicitly, or
// makes a Web API request. Status and preview deliberately do not contact it.
const spotifyBin = "/opt/spotify/soloist"
const spotifyEndpoint = "127.0.0.1:9090"

var spotifyURI = regexp.MustCompile("^spotify:(track|episode|album|playlist):[0-9A-Za-z]{22}$")

type spotifyCommand struct {
	Operation string `json:"operation"`
	URI       string `json:"uri,omitempty"`
	Value     *int   `json:"value,omitempty"`
	Execute   bool   `json:"execute,omitempty"`
}

func (c spotifyCommand) args() ([]string, error) {
	var a []string
	bad := errors.New("invalid Spotify command")
	switch c.Operation {
	case "play", "queue_track":
		if c.Value != nil || c.URI != "" && !spotifyURI.MatchString(c.URI) {
			return nil, bad
		}
		if c.Operation == "queue_track" && !strings.HasPrefix(c.URI, "spotify:track:") {
			return nil, bad
		}
		op := "play"
		if c.Operation == "queue_track" {
			op = "add-to-queue"
		}
		a = []string{op}
		if c.URI != "" {
			a = append(a, c.URI)
		}
	case "volume", "seek":
		max := 100
		if c.Operation == "seek" {
			max = 24 * 60 * 60 * 1000
		}
		if c.Value == nil || *c.Value < 0 || *c.Value > max || c.URI != "" {
			return nil, bad
		}
		a = []string{c.Operation, strconv.Itoa(*c.Value)}
	case "pause", "next", "previous", "check", "shuffle_on", "shuffle_off", "repeat_off", "repeat_context", "repeat_track":
		if c.URI != "" || c.Value != nil {
			return nil, bad
		}
		switch c.Operation {
		case "previous":
			a = []string{"prev"}
		case "check":
			a = []string{"status"}
		default:
			a = strings.Split(c.Operation, "_")
		}
	default:
		return nil, bad
	}
	return append(append([]string{"ctl"}, a...), "--ws", spotifyEndpoint), nil
}

type spotifyController struct {
	enabled   bool
	installed func() bool
	run       func(context.Context, []string) error
	gate      chan struct{}
}

func newSpotifyController() *spotifyController {
	return &spotifyController{enabled: os.Getenv("YAGPT_SPOTIFY_SOLOIST_CONTROL") == "1", gate: make(chan struct{}, 1), installed: func() bool {
		st, e := os.Lstat(spotifyBin)
		if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 || st.Mode().Perm()&0022 != 0 {
			return false
		}
		sys, ok := st.Sys().(*syscall.Stat_t)
		return ok && sys.Uid == 0
	}, run: func(ctx context.Context, args []string) error {
		cmd := exec.CommandContext(ctx, spotifyBin, args...)
		cmd.WaitDelay = time.Second
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/tmp", "LC_ALL=C"}
		// Discard both streams: no account names, device IDs or raw stderr in UI/logs.
		return cmd.Run()
	}}
}
func (s *core) registerSpotify(mux *http.ServeMux) {
	s.registerStationSpotify(mux)
	s.registerSpotifyWith(mux, newSpotifyController())
}
func (s *core) registerSpotifyWith(mux *http.ServeMux, c *spotifyController) {
	mux.HandleFunc("GET /v1/spotify/status", s.protected(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		installed := c.installed()
		mode := "staged"
		if c.enabled && installed {
			mode = "control_enabled"
		}
		respond(w, 200, map[string]any{"mode": mode, "adapter": "spotify_soloist", "enabled": c.enabled, "ctl_installed": installed, "paired": nil, "playback_verified": false, "station_audio_routed": false, "setup_url": "https://developer.spotify.com/personal/documentation/soloist/tutorials/getting-started"})
	}))
	mux.HandleFunc("POST /v1/spotify/search-link", s.protected(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var q struct {
			Query string `json:"query"`
		}
		if !decode(w, r, &q) {
			return
		}
		q.Query = strings.TrimSpace(q.Query)
		if !validMusicQuery(q.Query) {
			fail(w, 400, "invalid_query", "Enter a shorter Spotify search query")
			return
		}
		respond(w, 200, map[string]any{"url": "https://open.spotify.com/search/" + url.PathEscape(q.Query), "executed": false})
	}))
	mux.HandleFunc("POST /v1/spotify/control", s.protected(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var req spotifyCommand
		if !decode(w, r, &req) {
			return
		}
		args, e := req.args()
		if e != nil {
			fail(w, 400, "invalid_spotify_command", "Unsupported Spotify command or arguments")
			return
		}
		if !req.Execute {
			respond(w, 200, map[string]any{"operation": req.Operation, "executed": false, "mode": "preview"})
			return
		}
		if !c.enabled || !c.installed() {
			fail(w, 409, "spotify_not_ready", "Spotify Soloist control is not configured")
			return
		}
		select {
		case c.gate <- struct{}{}:
			defer func() { <-c.gate }()
		default:
			fail(w, 429, "spotify_busy", "Another Spotify command is active")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		if e = c.run(ctx, args); e != nil {
			if ctx.Err() != nil {
				fail(w, 504, "spotify_timeout", "Spotify operation timed out or was cancelled; outcome unknown")
				return
			}
			var x *exec.ExitError
			if errors.As(e, &x) && x.ExitCode() == 2 {
				fail(w, 503, "spotify_offline", "Cannot reach the local Soloist control endpoint")
				return
			}
			fail(w, 502, "spotify_control_failed", "Soloist did not confirm the command; check pairing and local audio")
			return
		}
		respond(w, 200, map[string]any{"operation": req.Operation, "executed": true, "playback_verified": false})
	}))
}
