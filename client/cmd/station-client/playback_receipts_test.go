package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPlaybackOutboxTransportRetry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "eof.json")
	q := &playbackOutbox{path: path}
	rec := playbackReceipt{strings.Repeat("a", 32), strings.Repeat("b", 32), "eof", time.Now().UTC()}
	if e := q.add(rec); e != nil {
		t.Fatal(e)
	}
	if e := q.add(rec); e != nil {
		t.Fatal(e)
	}
	if n, e := q.read(); e != nil || len(n) != 1 {
		t.Fatal(n, e)
	}
	if e := q.flush(context.Background(), func(context.Context, playbackReceipt) error { return errors.New("offline") }); e == nil {
		t.Fatal("dropped offline")
	}
	restarted := &playbackOutbox{path: path}
	sent := 0
	if e := restarted.flush(context.Background(), func(_ context.Context, r playbackReceipt) error {
		if r.JobID != rec.JobID || r.MediaID != rec.MediaID {
			t.Fatal(r)
		}
		sent++
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	if r, e := q.read(); sent != 1 || e != nil || len(r) != 0 {
		t.Fatal(sent, r, e)
	}
	rec.FinishedAt = time.Now().Add(-2 * time.Hour)
	if e := q.add(rec); e != nil {
		t.Fatal(e)
	}
	if e := q.flush(context.Background(), func(context.Context, playbackReceipt) error { t.Fatal("stale playback reported"); return nil }); e != nil {
		t.Fatal(e)
	}
}
func TestPlaybackOutboxRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "other")
	if err := os.WriteFile(target, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "eof")
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	q := &playbackOutbox{path: path}
	if _, e := q.read(); e == nil {
		t.Fatal("followed symlink")
	}
}
func TestPlaybackNaturalWAVOnly(t *testing.T) {
	for _, tc := range []string{"eof", "partial", "error", "stop", "cancel", "pause-resume"} {
		t.Run(tc, func(t *testing.T) {
			d := t.TempDir()
			p := newOwnedPlayer(d)
			p.idle = func() bool { return true }
			a := make(chan struct{})
			ready := make(chan struct{})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p.start = func(ctx context.Context, f *mediaFile, pos int64) (func() error, error) {
				return func() error {
					close(ready)
					select {
					case <-a:
					case <-ctx.Done():
						return nil
					}
					if tc == "error" {
						return errors.New("decoder failed")
					}
					if tc != "partial" {
						p.sent.Store(f.pcm.length - pos)
					}
					return nil
				}, nil
			}
			file, e := os.CreateTemp(d, "fake")
			if e != nil {
				t.Fatal(e)
			}
			if e = p.loadJob(ctx, &mediaFile{file, mediaPCM{44, 960000, 16000, 1}}, strings.Repeat("a", 32), strings.Repeat("b", 32)); e != nil {
				t.Fatal(e)
			}
			<-ready
			switch tc {
			case "stop":
				_, e = p.control(ctx, "playback_stop")
			case "cancel":
				cancel()
			case "pause-resume":
				_, e = p.control(ctx, "playback_pause")
				if e != nil {
					t.Fatal(e)
				}
				if r, _ := p.out.read(); len(r) != 0 {
					t.Fatal("EOF on pause")
				}
				ready = make(chan struct{})
				_, e = p.control(ctx, "playback_resume")
				if e != nil {
					t.Fatal(e)
				}
				<-ready
				close(a)
			default:
				close(a)
			}
			if e != nil {
				t.Fatal(e)
			}
			limit := time.Now().Add(time.Second)
			for {
				p.mu.Lock()
				done := p.file == nil
				p.mu.Unlock()
				if done {
					break
				}
				if time.Now().After(limit) {
					t.Fatal("player did not finish")
				}
				time.Sleep(time.Millisecond)
			}
			rows, e := p.out.read()
			if e != nil {
				t.Fatal(e)
			}
			want := tc == "eof" || tc == "pause-resume"
			if (len(rows) == 1) != want {
				t.Fatal("unexpected EOF count", len(rows))
			}
		})
	}
}
