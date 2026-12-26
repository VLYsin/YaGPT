// Package esphomevoice wires the ESPHome Native API to station audio: it
// starts a Home Assistant Voice Assistant pipeline, streams microphone PCM
// (16 kHz mono s16le) and plays TTS PCM returned by Home Assistant.
package esphomevoice

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"yagpt-client/internal/esphomeapi"
)

// Audio abstracts station microphone capture and speaker playback.
// Capture returns 16 kHz mono signed 16-bit little-endian PCM;
// Playback accepts the same format.
type Audio interface {
	OpenCapture(ctx context.Context) (io.ReadCloser, error)
	OpenPlayback(ctx context.Context) (io.WriteCloser, error)
}

// Logger is a minimal logging function.
type Logger func(format string, args ...any)

// Satellite manages one Home Assistant voice-assistant session.
type Satellite struct {
	mu            sync.Mutex
	audio         Audio
	logf          Logger
	session       *esphomeapi.Session
	capture       io.ReadCloser
	captureCancel context.CancelFunc
	playback      io.WriteCloser
	busy          atomic.Bool
	pipeline      context.Context
	finish        context.CancelFunc
	watchdog      func() bool
}

func New(audio Audio, logf Logger) *Satellite {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Satellite{audio: audio, logf: logf}
}

// Callbacks returns the ESPHome API callbacks driving the satellite.
func (s *Satellite) Callbacks() esphomeapi.Callbacks {
	return esphomeapi.Callbacks{
		OnVoiceAssistantSubscribe: s.onSubscribe,
		OnVoiceAssistantResponse:  s.onResponse,
		OnVoiceAssistantEvent:     s.onEvent,
		OnVoiceAssistantAudio:     s.onAudio,
		OnDisconnect:              func(sess *esphomeapi.Session) { s.onSubscribe(sess, false, 0) },
	}
}

func (s *Satellite) onSubscribe(sess *esphomeapi.Session, subscribe bool, flags uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if subscribe {
		if s.busy.Load() && s.session != sess {
			return // Only the owner may interrupt an active turn.
		}
		s.session = sess
		s.logf("voice assistant subscribed flags=%d", flags)
	} else if s.session == sess {
		s.session = nil
		s.stopLocked()
	}
}

func (s *Satellite) onResponse(sess *esphomeapi.Session, resp esphomeapi.VoiceAssistantResponse) {
	s.logf("voice assistant response port=%d error=%t", resp.Port, resp.Error)
	if resp.Error {
		s.mu.Lock()
		if s.session == sess {
			s.stopLocked()
		}
		s.mu.Unlock()
	}
}

func (s *Satellite) onEvent(sess *esphomeapi.Session, ev esphomeapi.VoiceAssistantEventResponse) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session != sess || !s.busy.Load() {
		return
	}
	switch ev.EventType {
	case esphomeapi.VoiceEventRunEnd:
		s.closePlaybackLocked() // Drain even if HA omitted an explicit TTS end.
		s.stopLocked()
	case esphomeapi.VoiceEventError:
		s.stopLocked()
	case esphomeapi.VoiceEventIntentStart, esphomeapi.VoiceEventSTTEnd, esphomeapi.VoiceEventSTTVADEnd:
		s.stopCaptureLocked()
	case esphomeapi.VoiceEventTTSEnd, esphomeapi.VoiceEventTTSStreamEnd:
		s.closePlaybackLocked()
	case esphomeapi.VoiceEventSTTVADStart:
		s.logf("HA VAD started")
	}
}

// onAudio receives TTS PCM from Home Assistant.
func (s *Satellite) onAudio(sess *esphomeapi.Session, data []byte, end bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session != sess || !s.busy.Load() || s.pipeline.Err() != nil {
		return
	}
	if len(data) > 0 {
		if s.playback == nil {
			w, err := s.audio.OpenPlayback(s.pipeline)
			if err != nil {
				s.logf("playback open failed: %v", err)
				return
			}
			s.playback = w
		}
		if _, err := s.playback.Write(data); err != nil {
			s.logf("playback write failed: %v", err)
			s.closePlaybackLocked()
		}
	}
	if end {
		s.closePlaybackLocked()
	}
}

// Trigger starts a Voice Assistant pipeline on the subscribed Home Assistant client.
func (s *Satellite) Trigger(ctx context.Context, wakePhrase string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.session
	if sess == nil {
		return errors.New("esphomevoice: no Home Assistant voice assistant subscriber")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.busy.Load() {
		return errors.New("esphomevoice: voice pipeline already active")
	}
	id := randomConversationID()
	if err := sess.SendVoiceAssistantRequest(esphomeapi.VoiceAssistantRequest{Start: true, ConversationID: id, WakeWordPhrase: wakePhrase}); err != nil {
		return err
	}
	run, finish := context.WithTimeout(ctx, 90*time.Second)
	capCtx, cancel := context.WithCancel(run)
	rc, err := s.audio.OpenCapture(capCtx)
	if err != nil {
		cancel()
		finish()
		_ = sess.SendVoiceAssistantRequest(esphomeapi.VoiceAssistantRequest{Start: false, ConversationID: id})
		return err
	}
	s.capture = rc
	s.captureCancel = cancel
	s.pipeline, s.finish = run, finish
	s.busy.Store(true)
	s.watchdog = context.AfterFunc(run, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.pipeline == run {
			if errors.Is(run.Err(), context.DeadlineExceeded) {
				s.logf("voice pipeline timed out")
			}
			s.stopLocked()
		}
	})
	s.logf("voice pipeline started")
	go s.captureLoop(run, capCtx, sess, rc)
	return nil
}

func (s *Satellite) captureLoop(run, ctx context.Context, sess *esphomeapi.Session, rc io.ReadCloser) {
	buf := make([]byte, 1024)
	for {
		n, err := rc.Read(buf)
		if ctx.Err() != nil {
			break
		}
		if n > 0 {
			if e := sess.SendVoiceAssistantAudio(buf[:n], false); e != nil {
				s.logf("send audio failed: %v", e)
				break
			}
		}
		if err != nil {
			break
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// A delayed EOF must not end the next turn on the same connection.
	if s.pipeline == run && run.Err() == nil {
		s.stopCaptureLocked()
		_ = sess.SendVoiceAssistantAudio(nil, true)
	}
}

func (s *Satellite) stopCaptureLocked() {
	if s.capture != nil {
		if s.captureCancel != nil {
			s.captureCancel()
		}
		_ = s.capture.Close()
		s.capture = nil
		s.captureCancel = nil
	}
}

func (s *Satellite) closePlaybackLocked() {
	if s.playback != nil {
		if err := s.playback.Close(); err != nil && s.pipeline != nil && s.pipeline.Err() == nil {
			s.logf("playback drain failed")
		}
		s.playback = nil
	}
}

func (s *Satellite) stopLocked() {
	if s.watchdog != nil {
		s.watchdog()
		s.watchdog = nil
	}
	if s.finish != nil {
		s.finish()
		s.finish, s.pipeline = nil, nil
	}
	s.stopCaptureLocked()
	s.closePlaybackLocked()
	s.busy.Store(false)
}

// Stop ends any active capture/playback.
func (s *Satellite) Stop() {
	s.mu.Lock()
	s.stopLocked()
	s.mu.Unlock()
}

// Busy reports whether a pipeline is active.
func (s *Satellite) Busy() bool {
	// Audio callbacks can hold their own locks while reading the status.
	// Never wait for the state mutex from this read-only path.
	return s.busy.Load()
}

func randomConversationID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return hex.EncodeToString([]byte(time.Now().Format("150405.000")))
	}
	return hex.EncodeToString(b[:])
}
