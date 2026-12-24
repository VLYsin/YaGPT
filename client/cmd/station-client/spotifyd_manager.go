package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const spotifydArchivePath = "/data/opt/spotify-direct/spotifyd.tgz"
const spotifydArchiveSHA = "41167ae32eaa511b475ad63c7733f91f5d8ee50290c653964d03bd1b6aa15a48"
const spotifydELFSHA = "fc8952b57661b1f593fca95071f1b14c61068347cb2a33ea9e103a6c2861d635"
const spotifydMaxArchive = 8 << 20

func fileSHA256(path string, limit int64) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, limit+1))
	if e != nil || n > limit {
		return "", errors.New("file too large or unreadable")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func extractVerifiedSpotifyd(archive, dir, wantArchiveSHA, wantELFSHA string) (string, func(), error) {
	st, e := os.Stat(archive)
	if e != nil || !st.Mode().IsRegular() || st.Size() < 1 || st.Size() > spotifydMaxArchive {
		return "", nil, errors.New("Spotifyd archive unavailable")
	}
	sum, e := fileSHA256(archive, spotifydMaxArchive)
	if e != nil || !strings.EqualFold(sum, wantArchiveSHA) {
		return "", nil, errors.New("Spotifyd archive hash mismatch")
	}
	f, e := os.Open(archive)
	if e != nil {
		return "", nil, e
	}
	defer f.Close()
	gz, e := gzip.NewReader(f)
	if e != nil {
		return "", nil, errors.New("invalid Spotifyd archive")
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for i := 0; i < 16; i++ {
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return "", nil, errors.New("invalid Spotifyd archive")
		}
		name := strings.TrimPrefix(h.Name, "./")
		if h.Typeflag != tar.TypeReg || name != "spotifyd" || h.Size < 1 || h.Size > 24<<20 {
			continue
		}
		out := filepath.Join(dir, "spotifyd")
		bf, e := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
		if e != nil {
			return "", nil, e
		}
		hsh := sha256.New()
		_, e = io.Copy(io.MultiWriter(bf, hsh), io.LimitReader(tr, h.Size+1))
		if e != nil {
			bf.Close()
			_ = os.Remove(out)
			return "", nil, e
		}
		if e = bf.Close(); e != nil {
			_ = os.Remove(out)
			return "", nil, e
		}
		if !strings.EqualFold(hex.EncodeToString(hsh.Sum(nil)), wantELFSHA) {
			_ = os.Remove(out)
			return "", nil, errors.New("Spotifyd binary hash mismatch")
		}
		return out, func() { _ = os.RemoveAll(dir) }, nil
	}
	return "", nil, errors.New("Spotifyd binary missing in archive")
}

func spotifyMemAvailable() (uint64, error) {
	raw, e := os.ReadFile("/proc/meminfo")
	if e != nil {
		return 0, e
	}
	for _, l := range strings.Split(string(raw), "\n") {
		f := strings.Fields(l)
		if len(f) >= 2 && f[0] == "MemAvailable:" {
			n, e := strconv.ParseUint(f[1], 10, 64)
			return n, e
		}
	}
	return 0, errors.New("MemAvailable missing")
}

type spotifydRunner struct {
	archive, stateDir, cachePath string
	idle                         time.Duration
	memAvail                     func() (uint64, error)
	busy                         func() bool
	prepare                      func(string, string) (string, func(), error)
	start                        func(context.Context, string, []string) (func() error, error)
	poll                         time.Duration
	now                          func() time.Time
}

func (r *spotifydRunner) profile() (name string, volume, bitrate int, err error) {
	raw, e := os.ReadFile(filepath.Join(r.stateDir, "spotify-staged.json"))
	if e != nil || len(raw) > 4096 {
		return "", 0, 0, errors.New(" staged Spotify profile unavailable")
	}
	var p stagedSpotify
	if json.Unmarshal(raw, &p) != nil || p.Mode != "staged" || p.Adapter != "spotifyd" || p.Settings.Volume == nil {
		return "", 0, 0, errors.New("invalid staged Spotify profile")
	}
	s := p.Settings
	if s.Name == "" || strings.TrimSpace(s.Name) != s.Name || len([]rune(s.Name)) > 48 || *s.Volume < 0 || *s.Volume > 100 || (s.Bitrate != 96 && s.Bitrate != 160 && s.Bitrate != 320) {
		return "", 0, 0, errors.New("invalid staged Spotify profile")
	}
	return s.Name, *s.Volume, s.Bitrate, nil
}

func (r *spotifydRunner) run(ctx context.Context) error {
	name, volume, bitrate, e := r.profile()
	if e != nil {
		return e
	}
	avail, e := r.memAvail()
	if e != nil || avail < 50000 {
		return errors.New("not enough free memory for Spotifyd (need 50000 KiB)")
	}
	dir, e := os.MkdirTemp("", "yagpt-spotifyd-")
	if e != nil {
		return e
	}
	if e = os.Chmod(dir, 0700); e != nil {
		os.RemoveAll(dir)
		return e
	}
	bin, cleanup, e := r.prepare(r.archive, dir)
	if e != nil {
		os.RemoveAll(dir)
		return e
	}
	defer cleanup()
	args := []string{"--no-audio-cache", "--backend", "alsa", "--device", "default", "--device-name", name, "--initial-volume", fmt.Sprint(volume), "--bitrate", fmt.Sprint(bitrate), "--cache-path", r.cachePath}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	wait, e := r.start(child, bin, args)
	if e != nil {
		return e
	}
	done := make(chan error, 1)
	go func() { done <- wait() }()
	idleSince := r.now()
	tick := r.poll
	if tick <= 0 {
		tick = 5 * time.Second
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			cancel()
			<-done
			return nil
		case err := <-done:
			if err != nil && ctx.Err() == nil && child.Err() == nil {
				return errors.New("Spotifyd stopped unexpectedly")
			}
			return nil
		case <-t.C:
			if r.busy() {
				idleSince = r.now()
			} else if r.now().Sub(idleSince) >= r.idle {
				cancel()
				<-done
				return nil
			}
		}
	}
}

func runSpotifydOnDemand(ctx context.Context, c *client, args []string) error {
	f := flag.NewFlagSet("spotifyd-run", flag.ContinueOnError)
	enable := f.Bool("enable", false, "explicitly enable temporary Spotifyd launch")
	idle := f.Duration("idle", 15*time.Minute, "stop after audio has been idle this long")
	cache := f.String("cache", "/data/opt/spotify-direct/cache", "Spotify credentials cache (no audio cache)")
	if e := f.Parse(args); e != nil {
		return e
	}
	if !*enable {
		return errors.New("Spotifyd launch requires --enable; nothing is started implicitly")
	}
	if *idle < time.Minute || *idle > 2*time.Hour || c.cfg.StateDir == "" || strings.ContainsAny(*cache, "\r\n") {
		return errors.New("invalid Spotifyd idle or cache settings")
	}
	r := &spotifydRunner{
		archive: spotifydArchivePath, stateDir: c.cfg.StateDir, cachePath: *cache, idle: *idle,
		memAvail: spotifyMemAvailable,
		busy:     func() bool { return !audioIdle() },
		prepare: func(archive, dir string) (string, func(), error) {
			return extractVerifiedSpotifyd(archive, dir, spotifydArchiveSHA, spotifydELFSHA)
		},
		start: func(ctx context.Context, bin string, args []string) (func() error, error) {
			cmd := exec.CommandContext(ctx, bin, args...)
			cmd.Stdout = io.Discard
			cmd.Stderr = io.Discard
			if e := cmd.Start(); e != nil {
				return nil, errors.New("Spotifyd start failed")
			}
			return cmd.Wait, nil
		},
		now: time.Now,
	}
	return r.run(ctx)
}
