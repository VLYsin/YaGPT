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
	busy          bool
	watchdog      *time.Timer
	conversation  atomic.Value // string
}

func New(audio Audio, logf Logger) *Satellite {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	s := &Satellite{audio: audio, logf: logf}
	s.conversation.Store("")
	return s
}

// Callbacks returns the ESPHome API callbacks driving the satellite.
func (s *Satellite) Callbacks() esphomeapi.Callbacks {
	return esphomeapi.Callbacks{
		OnVoiceAssistantSubscribe: s.onSubscribe,
		OnVoiceAssistantResponse:  s.onResponse,
		OnVoiceAssistantEvent:     s.onEvent,
		OnVoiceAssistantAudio:     s.onAudio,
		OnVoiceAssistantAnnounce:  s.onAnnounce,
	}
}

func (s *Satellite) onSubscribe(sess *esphomeapi.Session, subscribe bool, flags uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if subscribe {
		s.session = sess
		s.logf("voice assistant subscribed flags=%d", flags)
	} else if s.session == sess {
		s.session = nil
		s.logf("voice assistant unsubscribed")
	}
	if !subscribe {
		s.stopLocked()
	}
}

func (s *Satellite) onResponse(_ *esphomeapi.Session, resp esphomeapi.VoiceAssistantResponse) {
	s.logf("voice assistant response port=%d error=%t", resp.Port, resp.Error)
	if resp.Error {
		s.mu.Lock()
		s.stopLocked()
		s.mu.Unlock()
	}
}

func (s *Satellite) onEvent(_ *esphomeapi.Session, ev esphomeapi.VoiceAssistantEventResponse) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch ev.EventType {
	case esphomeapi.VoiceEventError, esphomeapi.VoiceEventRunEnd, esphomeapi.VoiceEventIntentStart, esphomeapi.VoiceEventSTTEnd:
		s.stopCaptureLocked()
	case esphomeapi.VoiceEventTTSEnd, esphomeapi.VoiceEventTTSStreamEnd:
		s.closePlaybackLocked()
	case esphomeapi.VoiceEventSTTVADEnd:
		s.stopCaptureLocked()
	case esphomeapi.VoiceEventSTTVADStart:
		s.logf("HA VAD started")
	}
	if ev.EventType == esphomeapi.VoiceEventRunEnd || ev.EventType == esphomeapi.VoiceEventError {
		s.stopLocked()
	}
}

// onAudio receives TTS PCM from Home Assistant.
func (s *Satellite) onAudio(_ *esphomeapi.Session, data []byte, end bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(data) > 0 {
		if s.playback == nil {
			w, err := s.audio.OpenPlayback(context.Background())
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

func (s *Satellite) onAnnounce(sess *esphomeapi.Session, req esphomeapi.VoiceAssistantAnnounceRequest) {
	s.logf("announce requested: text=%q media=%q", req.Text, req.MediaID)
	// Phase 2 has no local announcement TTS; report failure so Home Assistant can fall back.
	go func() { _ = sess.SendAnnounceFinished(false) }()
}

// Trigger starts a Voice Assistant pipeline on the subscribed Home Assistant client.
func (s *Satellite) Trigger(ctx context.Context, wakePhrase string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.session
	if sess == nil {
		return errors.New("esphomevoice: no Home Assistant voice assistant subscriber")
	}
	if s.busy {
		return errors.New("esphomevoice: voice pipeline already active")
	}
	id := randomConversationID()
	if err := sess.SendVoiceAssistantRequest(esphomeapi.VoiceAssistantRequest{Start: true, ConversationID: id, WakeWordPhrase: wakePhrase}); err != nil {
		return err
	}
	s.conversation.Store(id)
	capCtx, cancel := context.WithCancel(ctx)
	rc, err := s.audio.OpenCapture(capCtx)
	if err != nil {
		cancel()
		_ = sess.SendVoiceAssistantRequest(esphomeapi.VoiceAssistantRequest{Start: false, ConversationID: id})
		return err
	}
	s.capture = rc
	s.captureCancel = cancel
	s.busy = true
	s.watchdog = time.AfterFunc(90*time.Second, s.onWatchdog)
	s.logf("voice pipeline started id=%s wake=%q", id, wakePhrase)
	go s.captureLoop(capCtx, sess, rc)
	return nil
}

func (s *Satellite) captureLoop(ctx context.Context, sess *esphomeapi.Session, rc io.ReadCloser) {
	buf := make([]byte, 1024)
	for {
		n, err := rc.Read(buf)
		if n > 0 {
			if e := sess.SendVoiceAssistantAudio(buf[:n], false); e != nil {
				s.logf("send audio failed: %v", e)
				break
			}
		}
		if err != nil {
			break
		}
		if ctx.Err() != nil {
			break
		}
	}
	_ = sess.SendVoiceAssistantAudio(nil, true)
	s.mu.Lock()
	if s.capture == rc {
		s.capture = nil
		s.captureCancel = nil
	}
	s.mu.Unlock()
	_ = rc.Close()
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
		_ = s.playback.Close()
		s.playback = nil
	}
}

func (s *Satellite) stopLocked() {
	s.stopCaptureLocked()
	s.closePlaybackLocked()
	if s.watchdog != nil {
		s.watchdog.Stop()
		s.watchdog = nil
	}
	s.busy = false
}

func (s *Satellite) onWatchdog() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.busy {
		return
	}
	s.logf("voice pipeline timed out")
	s.stopLocked()
}

// Stop ends any active capture/playback.
func (s *Satellite) Stop() {
	s.mu.Lock()
	s.stopLocked()
	s.mu.Unlock()
}

// Busy reports whether a pipeline is active.
func (s *Satellite) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy
}

func randomConversationID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return hex.EncodeToString([]byte(time.Now().Format("150405.000")))
	}
	return hex.EncodeToString(b[:])
}
