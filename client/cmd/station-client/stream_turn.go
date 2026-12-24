package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
)

// Stream playback is opt-in. allowed must be concurrency-safe and reflect mute
// and ownership of audio focus. sink must stop on ctx.Done; it borrows the WAV
// until it returns. A nonzero count means that many whole chunks were consumed;
// a sink error may also indicate partial playback: never retry a failed turn.
func (c *client) streamTurn(ctx context.Context, input []byte, session string, allowed func() bool, sink func(context.Context, []byte) error) (int, error) {
	if allowed == nil || sink == nil || !allowed() || !validWAV(input, true) || len(input) > 1<<20 {
		return 0, errors.New("stream unavailable or invalid input")
	}
	path := "/turn-stream"
	if session != "" {
		if !opaqueJobID.MatchString(session) {
			return 0, errors.New("invalid dialogue ID")
		}
		path += "?session_id=" + session
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		t := time.NewTicker(50 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if !allowed() {
					cancel()
					return
				}
			}
		}
	}()
	req, e := http.NewRequestWithContext(ctx, "POST", c.base+path, bytes.NewReader(input))
	if e != nil {
		return 0, e
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	req.Header.Set("X-Device-ID", c.cfg.ID)
	req.Header.Set("Content-Type", "audio/wav")
	req.Header.Set("Accept", "text/event-stream")
	res, e := c.http.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, errVoiceTransport
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		raw, _ := bounded(res.Body, 8192)
		var f struct{ Error struct{ Code string } }
		_ = json.Unmarshal(raw, &f)
		return 0, apiFailure{res.StatusCode, safeCode(f.Error.Code)}
	}
	ct, _, e := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if e != nil || ct != "text/event-stream" {
		return 0, errors.New("expected audio event stream")
	}
	return readTurnEvents(ctx, res.Body, allowed, sink)
}

var errTurnStream = errors.New("invalid or incomplete voice event stream")

func readTurnEvents(ctx context.Context, r io.Reader, allowed func() bool, sink func(context.Context, []byte) error) (int, error) {
	const chunkLimit = 2 << 20
	s := bufio.NewScanner(io.LimitReader(r, 9<<20))
	s.Buffer(make([]byte, 4096), 4*((chunkLimit+2)/3)+1024)
	count, total := 0, 0
	var rate uint32
	for s.Scan() {
		if ctx.Err() != nil {
			return count, ctx.Err()
		}
		kind := s.Text()
		if kind != "event: audio" && kind != "event: completed" && kind != "event: error" {
			return count, errTurnStream
		}
		if !s.Scan() || !bytes.HasPrefix(s.Bytes(), []byte("data: ")) {
			return count, errTurnStream
		}
		raw := s.Bytes()[6:]
		var obj struct {
			Index  *int
			WAV    []byte
			Chunks *int
			Code   string
		}
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if d.Decode(&obj) != nil || d.Decode(&struct{}{}) != io.EOF || !s.Scan() || len(s.Bytes()) != 0 {
			return count, errTurnStream
		}
		if !allowed() {
			return count, errors.New("mute or lost audio focus")
		}
		switch kind {
		case "event: audio":
			b := obj.WAV
			if obj.Index == nil || *obj.Index != count || obj.Chunks != nil || obj.Code != "" || count >= 16 || len(b) > chunkLimit || total+len(b) > 6<<20 || !validWAV(b, false) {
				return count, errTurnStream
			}
			var hz uint32
			for off := 12; off+8 <= len(b); {
				n := int(binary.LittleEndian.Uint32(b[off+4:]))
				if string(b[off:off+4]) == "fmt " {
					hz = binary.LittleEndian.Uint32(b[off+12:])
					break
				}
				off += 8 + n + n%2
			}
			if count > 0 && hz != rate {
				return count, errTurnStream
			}
			rate = hz
			if e := ctx.Err(); e != nil {
				return count, e
			}
			e := sink(ctx, b)
			total += len(b)
			clear(b)
			if e != nil {
				return count, e
			}
			count++
		default:
			if obj.Chunks == nil || *obj.Chunks != count || obj.Index != nil || obj.WAV != nil {
				return count, errTurnStream
			}
			if kind == "event: error" {
				return count, errors.New("voice stream failed: " + safeCode(obj.Code))
			}
			if count == 0 || strings.TrimSpace(obj.Code) != "" {
				return count, errTurnStream
			}
			return count, ctx.Err()
		}
	}
	if ctx.Err() != nil {
		return count, ctx.Err()
	}
	return count, errTurnStream
}
