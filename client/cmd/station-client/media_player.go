package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const mediaCap int64 = 24 << 20

var opaqueJobID = regexp.MustCompile("^[0-9a-f]{32}$")
var errPlayerBusy = errors.New("audio busy")

type mediaPCM struct {
	offset, length int64
	rate, channels int
}
type mediaSource interface {
	io.ReaderAt
	io.Closer
}
type mediaFile struct {
	mediaSource
	pcm mediaPCM
}

// Each read fetches at most 128 KiB from the pinned device origin. A media
// asset never occupies its full size on flash, tmpfs, or the Go heap.
type rangedMedia struct {
	c        *client
	id       string
	ctx      context.Context
	n, start int64
	cache    []byte
}

func (r *rangedMedia) Close() error { r.cache = nil; return nil }
func (r *rangedMedia) ReadAt(out []byte, pos int64) (int, error) {
	if pos < 0 || len(out) > 128<<10 {
		return 0, errors.New("invalid seek")
	}
	if len(out) == 0 {
		return 0, nil
	}
	if r.n > 0 && pos+int64(len(out)) > r.n {
		return 0, io.EOF
	}
	if pos >= r.start && pos+int64(len(out)) <= r.start+int64(len(r.cache)) {
		return copy(out, r.cache[pos-r.start:]), nil
	}
	end := pos + (128 << 10) - 1
	if r.n > 0 && end >= r.n {
		end = r.n - 1
	}
	req, e := http.NewRequestWithContext(r.ctx, "GET", r.c.base+"/media/"+r.id, nil)
	if e != nil {
		return 0, e
	}
	req.Header.Set("Authorization", "Bearer "+r.c.cfg.Token)
	req.Header.Set("X-Device-ID", r.c.cfg.ID)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", pos, end))
	req.Header.Set("Accept-Encoding", "identity")
	resp, e := r.c.http.Do(req)
	if e != nil {
		return 0, errors.New("media unavailable")
	}
	defer resp.Body.Close()
	cr := strings.Split(resp.Header.Get("Content-Range"), "/")
	if len(cr) != 2 {
		return 0, errors.New("media range unsupported")
	}
	n, e := strconv.ParseInt(cr[1], 10, 64)
	if e != nil || n < 44 || n > mediaCap || (r.n != 0 && n != r.n) {
		return 0, errors.New("invalid media size")
	}
	if end >= n {
		end = n - 1
	}
	if resp.StatusCode != 206 || resp.Header.Get("Content-Type") != "audio/wav" || cr[0] != fmt.Sprintf("bytes %d-%d", pos, end) || end < pos || resp.ContentLength != end-pos+1 {
		return 0, errors.New("invalid media range")
	}
	r.cache, e = bounded(resp.Body, end-pos+1)
	if e != nil || int64(len(r.cache)) != end-pos+1 {
		r.cache = nil
		return 0, errors.New("incomplete media range")
	}
	r.n = n
	r.start = pos
	got := copy(out, r.cache)
	if got != len(out) {
		return got, io.EOF
	}
	return got, nil
}

func inspectMedia(r io.ReaderAt, n int64) (mediaPCM, error) {
	var p mediaPCM
	bad := errors.New("unsupported WAV")
	var h [16]byte
	if n < 44 || n > mediaCap {
		return p, bad
	}
	if _, err := r.ReadAt(h[:12], 0); err != nil || string(h[:4]) != "RIFF" || string(h[8:12]) != "WAVE" || int64(binary.LittleEndian.Uint32(h[4:8]))+8 != n {
		return p, bad
	}
	for pos, parts := int64(12), 0; pos < n; parts++ {
		if parts >= 256 || pos+8 > n {
			return p, bad
		}
		if _, err := r.ReadAt(h[:8], pos); err != nil {
			return p, bad
		}
		id := string(h[:4])
		sz := int64(binary.LittleEndian.Uint32(h[4:8]))
		pos += 8
		if pos+sz+(sz&1) > n {
			return p, bad
		}
		switch id {
		case "fmt ":
			if p.rate != 0 || sz < 16 {
				return p, bad
			}
			if _, err := r.ReadAt(h[:], pos); err != nil {
				return p, bad
			}
			p.channels = int(binary.LittleEndian.Uint16(h[2:4]))
			p.rate = int(binary.LittleEndian.Uint32(h[4:8]))
			if binary.LittleEndian.Uint16(h[:2]) != 1 || binary.LittleEndian.Uint16(h[14:16]) != 16 || p.channels < 1 || p.channels > 2 || p.rate < 8000 || p.rate > 48000 || int(binary.LittleEndian.Uint16(h[12:14])) != 2*p.channels || int(binary.LittleEndian.Uint32(h[8:12])) != 2*p.channels*p.rate {
				return p, bad
			}
		case "data":
			if p.offset != 0 {
				return p, bad
			}
			p.offset = pos
			p.length = sz
		}
		pos += sz + (sz & 1)
	}
	if p.rate == 0 || p.length == 0 || p.length%int64(2*p.channels) != 0 || p.length > int64(300*2*p.rate*p.channels) {
		return p, bad
	}
	return p, nil
}
func (c *client) fetchMedia(ctx context.Context, id string) (*mediaFile, error) {
	if !opaqueJobID.MatchString(id) {
		return nil, errors.New("invalid media ID")
	}
	r := &rangedMedia{c: c, id: id, ctx: ctx}
	var first [12]byte
	if _, e := r.ReadAt(first[:], 0); e != nil {
		return nil, e
	}
	pcm, e := inspectMedia(r, r.n)
	if e != nil {
		return nil, e
	}
	return &mediaFile{r, pcm}, nil
}

// Only the process created here is cancellable. Never signal other audio services.
type ownProcess struct {
	stop    context.CancelFunc
	done    chan struct{}
	started time.Time
}
type ownedPlayer struct {
	out            *playbackOutbox
	jobID, mediaID string
	openPos        int64
	sent           atomic.Int64

	mu          sync.Mutex
	stateDir    string
	radio       *stationRadio
	stream      *stationStream
	priority    int
	startRadio  func(context.Context, *stationRadio) (func() error, error)
	startStream func(context.Context, *stationStream) (func() error, error)
	file        *mediaFile
	pos         int64
	proc        *ownProcess
	pauseTimer  *time.Timer
	idle        func() bool
	lock        func() (func(), error)
	start       func(context.Context, *mediaFile, int64) (func() error, error)
}

func newOwnedPlayer(dir string) *ownedPlayer {
	p := &ownedPlayer{out: &playbackOutbox{path: dir + "/playback-eof.json"}, stateDir: dir, startRadio: startStationRadio, startStream: startStationStream, idle: audioIdle, lock: func() (func(), error) { return audioLock(dir) }}
	p.start = func(ctx context.Context, f *mediaFile, pos int64) (func() error, error) {
		pcm := f.pcm
		cmd := exec.CommandContext(ctx, "/usr/bin/aplay", "-q", "-D", "default", "-t", "raw", "-f", "S16_LE", "-r", strconv.Itoa(pcm.rate), "-c", strconv.Itoa(pcm.channels))
		// Playback uses its own cancellable request context, independent of the job ACK.
		if r, ok := f.mediaSource.(*rangedMedia); ok {
			r.ctx = ctx
		}
		src := &pcmProgress{source: io.NewSectionReader(f, pcm.offset+pos, pcm.length-pos), sent: &p.sent, gain: categoryVolume(p.stateDir, "music")}
		cmd.Stdin = src
		if e := cmd.Start(); e != nil {
			return nil, e
		}
		return func() error {
			e := cmd.Wait()
			if e == nil && p.sent.Load() != pcm.length-pos {
				return io.ErrUnexpectedEOF
			}
			return e
		}, nil
	}
	return p
}

type pcmProgress struct {
	source io.Reader
	sent   *atomic.Int64
	gain   int
}

func (r *pcmProgress) Read(b []byte) (int, error) {
	n, e := r.source.Read(b)
	r.sent.Add(int64(n))
	if r.gain >= 0 && r.gain < 100 {
		g := float64(r.gain) / 100
		for i := 0; i+1 < n; i += 2 {
			s := int16(binary.LittleEndian.Uint16(b[i : i+2]))
			r := math.Round(float64(s) * g)
			if r > 32767 {
				r = 32767
			} else if r < -32768 {
				r = -32768
			}
			binary.LittleEndian.PutUint16(b[i:i+2], uint16(int16(r)))
		}
	}
	return n, e
}
func (p *ownedPlayer) launch(ctx context.Context) error {
	p.sent.Store(0)
	p.openPos = p.pos
	release, e := p.lock()
	if e != nil {
		return errPlayerBusy
	}
	if !p.idle() {
		release()
		return errPlayerBusy
	}
	duration := 310 * time.Second
	if p.radio != nil || p.stream != nil {
		duration = 30 * time.Minute
	}
	child, stop := context.WithTimeout(ctx, duration)
	var wait func() error
	if p.radio != nil {
		meta := *p.radio
		meta.Volume = categoryVolume(p.stateDir, "music")
		wait, e = p.startRadio(child, &meta)
	} else if p.stream != nil {
		meta := *p.stream
		meta.Volume = categoryVolume(p.stateDir, "music")
		wait, e = p.startStream(child, &meta)
	} else {
		wait, e = p.start(child, p.file, p.pos)
	}
	if e != nil {
		stop()
		release()
		return e
	}
	proc := &ownProcess{stop, make(chan struct{}), time.Now()}
	p.proc = proc
	go func() {
		waitErr := wait()
		natural := waitErr == nil && child.Err() == nil
		stop()
		release()
		close(proc.done)
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.proc == proc {
			if natural && p.file != nil && p.jobID != "" && p.sent.Load() == p.file.pcm.length-p.openPos && p.out != nil {
				_ = p.out.add(playbackReceipt{JobID: p.jobID, MediaID: p.mediaID, Outcome: "eof", FinishedAt: time.Now().UTC()})
			}
			p.clear()
		}
	}()
	return nil
}
func (p *ownedPlayer) clear() {
	if p.pauseTimer != nil {
		p.pauseTimer.Stop()
		p.pauseTimer = nil
	}
	if p.file != nil {
		p.file.Close()
	}
	p.jobID = ""
	p.mediaID = ""
	p.radio = nil
	p.stream = nil
	p.file = nil
	p.proc = nil
	p.pos = 0
}
func (p *ownedPlayer) load(ctx context.Context, f *mediaFile) error {
	return p.loadJob(ctx, f, "", "")
}
func (p *ownedPlayer) loadJob(ctx context.Context, f *mediaFile, jobID, mediaID string) error {
	if jobID != "" || mediaID != "" {
		if !opaqueJobID.MatchString(jobID) || !opaqueJobID.MatchString(mediaID) {
			f.Close()
			return errors.New("invalid playback correlation")
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.file != nil || p.radio != nil || p.stream != nil {
		f.Close()
		return errPlayerBusy
	}
	p.file = f
	p.jobID = jobID
	p.mediaID = mediaID
	p.priority = focusPriorityMusic
	if e := p.launch(ctx); e != nil {
		p.clear()
		return e
	}
	return nil
}
func (p *ownedPlayer) control(ctx context.Context, op string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if op == "playback_status" {
		if p.proc != nil {
			return "YaGPT воспроизводит музыку.", nil
		}
		if p.file != nil || p.radio != nil || p.stream != nil {
			return "Воспроизведение YaGPT на паузе.", nil
		}
		return "Активного проигрывания YaGPT нет.", nil
	}
	if p.file == nil && p.radio == nil && p.stream == nil {
		if op == "playback_stop" {
			return "Активного проигрывания YaGPT нет.", nil
		}
		return "", errors.New("no active YaGPT media")
	}
	switch op {
	case "playback_pause", "playback_stop":
		if pr := p.proc; pr != nil {
			elapsed := time.Since(pr.started)
			pr.stop()
			<-pr.done
			p.proc = nil
			if p.file != nil {
				frame := int64(2 * p.file.pcm.channels)
				// Never skip ahead of bytes delivered: slow fetch or startup can make elapsed time misleading. ALSA buffering means resume position is approximate.
				advanced := int64(elapsed.Seconds()*float64(p.file.pcm.rate)) * frame
				delivered := p.sent.Load() / frame * frame
				if advanced > delivered {
					advanced = delivered
				}
				p.pos += advanced
				if p.pos >= p.file.pcm.length {
					p.pos = p.file.pcm.length - frame
				}
			}
		}
		if op == "playback_stop" {
			p.clear()
			return "Воспроизведение остановлено.", nil
		}
		if p.pauseTimer == nil {
			f, radio, stream := p.file, p.radio, p.stream
			p.pauseTimer = time.AfterFunc(5*time.Minute, func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				if p.file == f && p.radio == radio && p.stream == stream && p.proc == nil {
					p.clear()
				}
			})
		}
		return "Пауза.", nil
	case "playback_resume":
		if p.proc != nil {
			return "Уже играет.", nil
		}
		if e := p.launch(ctx); e != nil {
			return "", e
		}
		if p.pauseTimer != nil {
			p.pauseTimer.Stop()
			p.pauseTimer = nil
		}
		return "Воспроизведение продолжено.", nil
	default:
		return "", fmt.Errorf("unsupported media operation")
	}
}

func (p *ownedPlayer) loadRadio(ctx context.Context, s stationRadio) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.file != nil || p.radio != nil || p.stream != nil {
		return errPlayerBusy
	}
	p.radio = &s
	p.priority = focusPriorityMusic
	if e := p.launch(ctx); e != nil {
		p.clear()
		return e
	}
	return nil
}

func (p *ownedPlayer) loadStream(ctx context.Context, s stationStream) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.file != nil || p.radio != nil || p.stream != nil {
		return errPlayerBusy
	}
	p.stream = &s
	p.priority = focusPriorityMusic
	if e := p.launch(ctx); e != nil {
		p.clear()
		return e
	}
	return nil
}

// preempt stops owned music when a higher priority turn (voice or alarm)
// needs the speaker. It never touches Quasar/Alice processes: only our child.
func (p *ownedPlayer) preempt(ctx context.Context, priority int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.file == nil && p.radio == nil && p.stream == nil {
		return false
	}
	if p.priority >= priority {
		return false
	}
	if pr := p.proc; pr != nil {
		pr.stop()
		<-pr.done
		p.proc = nil
	}
	p.clear()
	return true
}
