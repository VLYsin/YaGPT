package main

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"syscall"
)

var errVoiceTransport = errors.New("server unavailable, TLS validation failed or request cancelled")

type feedbackKind uint8

const (
	fbNone feedbackKind = iota
	fbOffline
	fbAuth
	fbBusy
	fbNoSpeech
)

var fbNames = [...]string{"", "offline.wav", "auth.wav", "busy.wav", "no-speech.wav"}

const feedbackDir = "/data/opt/etc/yagpt-client/feedback"
const feedbackMax = 44 + 16000*2*5

func feedbackFor(e error) feedbackKind {
	if e == nil || errors.Is(e, context.Canceled) {
		return fbNone
	}
	if errors.Is(e, errVoiceTransport) {
		return fbOffline
	}
	var a apiFailure
	if !errors.As(e, &a) {
		return fbNone
	}
	switch {
	case a.code == "turn_cancelled":
		return fbNone
	case a.code == "auth_required" || a.status == 401:
		return fbAuth
	case a.code == "no_speech":
		return fbNoSpeech
	case a.status == 429 || a.code == "busy" || a.code == "rate_limited":
		return fbBusy
	}
	return fbNone
}

func trustedFeedback(dir string, k feedbackKind) []byte {
	if k < fbOffline || k > fbNoSpeech {
		return nil
	}
	d, e := syscall.Open(dir, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0)
	if e != nil {
		return nil
	}
	defer syscall.Close(d)
	var s syscall.Stat_t
	if syscall.Fstat(d, &s) != nil || int(s.Uid) != os.Geteuid() || s.Mode&0077 != 0 {
		return nil
	}
	fd, e := syscall.Openat(d, fbNames[k], syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if e != nil {
		return nil
	}
	f := os.NewFile(uintptr(fd), "feedback")
	defer f.Close()
	if syscall.Fstat(fd, &s) != nil || s.Mode&syscall.S_IFMT != syscall.S_IFREG || int(s.Uid) != os.Geteuid() || s.Mode&0077 != 0 || s.Nlink != 1 || s.Size < 46 || s.Size > feedbackMax {
		return nil
	}
	b, e := io.ReadAll(io.LimitReader(f, feedbackMax+1))
	if e != nil || int64(len(b)) != s.Size || !feedbackWAV(b) {
		return nil
	}
	return b
}
func feedbackWAV(b []byte) bool {
	if len(b) < 46 || len(b) > feedbackMax || len(b)%2 != 0 {
		return false
	}
	u := binary.LittleEndian
	return string(b[:4]) == "RIFF" && int(u.Uint32(b[4:])) == len(b)-8 && string(b[8:16]) == "WAVEfmt " && u.Uint32(b[16:]) == 16 && u.Uint16(b[20:]) == 1 && u.Uint16(b[22:]) == 1 && u.Uint32(b[24:]) == 16000 && u.Uint32(b[28:]) == 32000 && u.Uint16(b[32:]) == 2 && u.Uint16(b[34:]) == 16 && string(b[36:40]) == "data" && int(u.Uint32(b[40:])) == len(b)-44
}

func feedbackChime(k feedbackKind) []byte {
	if k < fbOffline || k > fbNoSpeech {
		return nil
	}
	const tone = 1600
	const gap = 640
	n := int(k)*(tone+gap) - gap
	b := make([]byte, 44+2*n)
	u := binary.LittleEndian
	copy(b, "RIFF")
	u.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	u.PutUint32(b[16:], 16)
	u.PutUint16(b[20:], 1)
	u.PutUint16(b[22:], 1)
	u.PutUint32(b[24:], 16000)
	u.PutUint32(b[28:], 32000)
	u.PutUint16(b[32:], 2)
	u.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	u.PutUint32(b[40:], uint32(2*n))
	for j := 0; j < n; j++ {
		t := j % (tone + gap)
		if t >= tone {
			continue
		}
		envelope := float64(min(t, tone-1-t, 160)) / 160
		v := int16(2800 * envelope * math.Sin(float64(t)*2*math.Pi*580/16000))
		u.PutUint16(b[44+j*2:], uint16(v))
	}
	return b
}

func emitVoiceFeedback(ctx context.Context, e error, playAndIndicate bool, allowed func() bool, load func(feedbackKind) []byte, output func(context.Context, []byte) error) {
	k := feedbackFor(e)
	if !playAndIndicate || k == fbNone || ctx.Err() != nil || !allowed() {
		return
	}
	b := load(k)
	if len(b) == 0 {
		b = feedbackChime(k)
	}
	if ctx.Err() == nil && allowed() {
		_ = output(ctx, b)
	}
}
func localVoiceFeedback(ctx context.Context, e error, playAndIndicate bool) {
	emitVoiceFeedback(ctx, e, playAndIndicate, func() bool { return micEnabled() && audioIdle() }, func(k feedbackKind) []byte { return trustedFeedback(feedbackDir, k) }, play)
}
