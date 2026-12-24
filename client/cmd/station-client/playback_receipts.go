package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// A completion is a first-party WAV end, not a radio EOF or successful start ACK.
// No audio bytes, URLs, user content or credential ever enter the journal.
type playbackReceipt struct {
	JobID      string    `json:"job_id"`
	MediaID    string    `json:"media_id"`
	Outcome    string    `json:"outcome"`
	FinishedAt time.Time `json:"finished_at"`
}
type playbackOutbox struct {
	mu   sync.Mutex
	path string
}

func (r playbackReceipt) valid() bool {
	return opaqueJobID.MatchString(r.JobID) && opaqueJobID.MatchString(r.MediaID) && r.Outcome == "eof" && !r.FinishedAt.IsZero()
}
func (q *playbackOutbox) read() ([]playbackReceipt, error) {
	f, e := os.OpenFile(q.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 16<<10 {
		return nil, errors.New("invalid playback outbox")
	}
	d := json.NewDecoder(io.LimitReader(f, 16<<10+1))
	d.DisallowUnknownFields()
	var rows []playbackReceipt
	if d.Decode(&rows) != nil || d.Decode(new(any)) != io.EOF || len(rows) > 64 {
		return nil, errors.New("invalid playback receipts")
	}
	seen := map[string]bool{}
	for _, r := range rows {
		if !r.valid() || seen[r.JobID] {
			return nil, errors.New("invalid playback receipt")
		}
		seen[r.JobID] = true
	}
	return rows, nil
}
func (q *playbackOutbox) save(rows []playbackReceipt) error {
	b, e := json.Marshal(rows)
	if e != nil {
		return e
	}
	if e = atomicWrite(q.path, b); e != nil {
		return e
	}
	dir, e := os.Open(filepath.Dir(q.path))
	if e != nil {
		return e
	}
	defer dir.Close()
	return dir.Sync()
}
func (q *playbackOutbox) add(r playbackReceipt) error {
	if !r.valid() {
		return errors.New("invalid EOF")
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	rows, e := q.read()
	if e != nil {
		return e
	}
	out := make([]playbackReceipt, 0, len(rows)+1)
	for _, v := range rows {
		if v.JobID == r.JobID {
			return nil
		}
		if time.Since(v.FinishedAt) < time.Hour {
			out = append(out, v)
		}
	}
	if len(out) >= 64 {
		return errors.New("playback outbox full")
	}
	return q.save(append(out, r))
}

// Retry on transport errors, including before the initial job ACK has settled.
// At most two at a time; delayed observations are diagnostics only on the server.
func (q *playbackOutbox) flush(ctx context.Context, send func(context.Context, playbackReceipt) error) error {
	q.mu.Lock()
	rows, e := q.read()
	q.mu.Unlock()
	if e != nil {
		return e
	}
	for i, r := range rows {
		if i >= 2 {
			break
		}
		if time.Since(r.FinishedAt) < time.Hour && r.FinishedAt.Before(time.Now().Add(10*time.Second)) {
			child, cancel := context.WithTimeout(ctx, 2*time.Second)
			e = send(child, r)
			cancel()
			var a apiFailure
			if e != nil && !(errors.As(e, &a) && (a.status == 404 || a.status == 410)) {
				return e
			}
		}
		q.mu.Lock()
		current, err := q.read()
		if err == nil {
			out := current[:0]
			for _, v := range current {
				if v.JobID != r.JobID {
					out = append(out, v)
				}
			}
			err = q.save(out)
		}
		q.mu.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}
func (p *ownedPlayer) flushPlaybackReceipts(ctx context.Context, c *client) error {
	if p.out == nil {
		return nil
	}
	return p.out.flush(ctx, func(ctx context.Context, r playbackReceipt) error {
		body := struct {
			MediaID    string    `json:"media_id"`
			Outcome    string    `json:"outcome"`
			FinishedAt time.Time `json:"finished_at"`
		}{r.MediaID, r.Outcome, r.FinishedAt}
		return c.json(ctx, "POST", "/jobs/"+r.JobID+"/playback", body, nil)
	})
}
