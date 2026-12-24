package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

type stagedSpotify struct {
	DeviceID string `json:"device_id"`
	Mode     string `json:"mode"`
	Adapter  string `json:"adapter"`
	Output   string `json:"audio_output"`
	Settings struct {
		Name    string `json:"name"`
		Volume  *int   `json:"volume"`
		Bitrate int    `json:"bitrate"`
	} `json:"settings"`
	AccountVerified *bool `json:"account_verified"`
	Apply           *bool `json:"apply"`
}

func (c *client) readSpotifyProfile(ctx context.Context, args []string) error {
	if len(args) > 1 || len(args) == 1 && args[0] != "--stage" {
		return errors.New("spotify-profile [--stage]")
	}
	err := c.fetchSpotifyProfile(ctx, len(args) == 1)
	if err == nil && len(args) == 1 {
		fmt.Println("Spotify profile staged; no player or audio changes")
	}
	return err
}
func (c *client) fetchSpotifyProfile(ctx context.Context, stage bool) error {
	b, _, e := c.request(ctx, "GET", "/spotify-profile", "", nil, 4096)
	if e != nil {
		return e
	}
	var p stagedSpotify
	v := json.NewDecoder(bytes.NewReader(b))
	v.DisallowUnknownFields()
	invalid := errors.New("invalid or active Spotify profile")
	if v.Decode(&p) != nil || v.Decode(new(any)) != io.EOF || p.DeviceID != c.cfg.ID || p.Mode != "staged" || p.Adapter != "spotifyd" || p.Output != "station" || p.Apply == nil || *p.Apply || p.AccountVerified == nil || *p.AccountVerified {
		return invalid
	}
	s := p.Settings
	if s.Name == "" || strings.TrimSpace(s.Name) != s.Name || utf8.RuneCountInString(s.Name) > 48 || s.Volume == nil || *s.Volume < 0 || *s.Volume > 100 || (s.Bitrate != 96 && s.Bitrate != 160 && s.Bitrate != 320) {
		return invalid
	}
	for _, r := range s.Name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" -_.", r) {
			return invalid
		}
	}
	if !stage {
		return json.NewEncoder(os.Stdout).Encode(p)
	}
	if e = os.MkdirAll(c.cfg.StateDir, 0700); e != nil {
		return e
	}
	b, e = json.Marshal(p)
	if e != nil {
		return e
	}
	path := filepath.Join(c.cfg.StateDir, "spotify-staged.json")
	if f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0); err == nil {
		st, e := f.Stat()
		same := false
		if e == nil && st.Mode().IsRegular() && st.Mode().Perm() == 0600 && st.Size() == int64(len(b)) {
			old, e := bounded(f, 4096)
			same = e == nil && bytes.Equal(old, b)
		}
		f.Close()
		if same {
			return nil
		}
	}
	return atomicWrite(path, b)
}

// Called from the single heartbeat loop only; waits once at serve shutdown.
type spotifyProfilePoll struct {
	next time.Time
	wg   sync.WaitGroup
}

func (p *spotifyProfilePoll) heartbeat(ctx context.Context, c *client, now time.Time, online bool) {
	if !online || ctx.Err() != nil || now.Before(p.next) {
		return
	}
	p.next = now.Add(30 * time.Second)
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		child, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		// Optional endpoint: older servers (404), timeouts and invalid profiles must
		// neither affect heartbeat nor replace the last valid cache.
		_ = c.fetchSpotifyProfile(child, true)
	}()
}
