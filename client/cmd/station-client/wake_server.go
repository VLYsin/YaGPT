package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"yagpt-client/internal/spotter"
)

const (
	wakeBlockIn  = 480 // 10 ms of 48 kHz PDM input
	wakeBlockOut = 160 // 10 ms of 16 kHz mono
	wakePreRoll  = 30  // 300 ms before speech onset
	wakeSilence  = 30  // 300 ms trailing silence ends an utterance
	wakeMaxUtt   = 48000
	wakeMaxFu    = 16000 * 6
)

type wakeMatch struct {
	Text        string `json:"text"`
	Kind        string `json:"kind"`
	HasQuestion *bool  `json:"has_question"`
}

func (c *client) wakeCheck(ctx context.Context, wav []byte, ringing bool) (wakeMatch, error) {
	mode := "idle"
	if ringing {
		mode = "ring"
	}
	raw, _, e := c.requestFull(ctx, "POST", "/wake-check?mode="+mode, "audio/wav", wav, 4096)
	if e != nil {
		return wakeMatch{}, e
	}
	var out wakeMatch
	if json.Unmarshal(raw, &out) != nil {
		return wakeMatch{}, errors.New("invalid wake response")
	}
	switch out.Kind {
	case "", "gemini", "gpt", "cancel", "stop", "snooze", "resume":
		return out, nil
	default:
		return wakeMatch{}, errors.New("invalid wake kind")
	}
}

func (c *client) speechCheck(ctx context.Context, wav []byte) (string, error) {
	raw, _, e := c.requestFull(ctx, "POST", "/speech-check", "audio/wav", wav, 4096)
	if e != nil {
		return "", e
	}
	var out struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &out) != nil {
		return "", errors.New("invalid speech response")
	}
	return out.Text, nil
}

func wakeLetters(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func wakeFollowSpeechOK(ctx context.Context, c *client, wav []byte) bool {
	cctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	text, e := c.speechCheck(cctx, wav)
	if e != nil {
		logWarnf("wake follow-up check unavailable")
		return ctx.Err() == nil
	}
	n := wakeLetters(text)
	if len([]rune(n)) < 2 {
		logDebugf("wake follow-up ignored: empty transcript")
		return false
	}
	for _, bad := range []string{"субтитр", "корректор", "редактор", "телефонныйзвонок", "аплодисмент"} {
		if strings.Contains(n, bad) {
			logDebugf("wake follow-up ignored: background")
			return false
		}
	}
	switch n {
	case "стоп", "отмена", "cancel", "stop", "музыка", "музыкамузыка", "спокойнаямузыка", "музыкамузыкамузыка":
		logDebugf("wake follow-up ignored: background")
		return false
	}
	return true
}

func wavFromPCM16k(pcm []int16) []byte {
	b := make([]byte, 44+len(pcm)*2)
	copy(b[0:4], "RIFF")
	binary.LittleEndian.PutUint32(b[4:8], uint32(36+len(pcm)*2))
	copy(b[8:12], "WAVE")
	copy(b[12:16], "fmt ")
	binary.LittleEndian.PutUint32(b[16:20], 16)
	binary.LittleEndian.PutUint16(b[20:22], 1)
	binary.LittleEndian.PutUint16(b[22:24], 1)
	binary.LittleEndian.PutUint32(b[24:28], 16000)
	binary.LittleEndian.PutUint32(b[28:32], 32000)
	binary.LittleEndian.PutUint16(b[32:34], 2)
	binary.LittleEndian.PutUint16(b[34:36], 16)
	copy(b[36:40], "data")
	binary.LittleEndian.PutUint32(b[40:44], uint32(len(pcm)*2))
	for i, v := range pcm {
		binary.LittleEndian.PutUint16(b[44+i*2:], uint16(v))
	}
	return b
}

func wakeHasExtraSpeech(text string) bool {
	parts := strings.Fields(strings.ToLower(strings.TrimSpace(text)))
	if len(parts) == 0 {
		return false
	}
	gem := map[string]bool{"джемини": true, "джимини": true, "жимини": true, "жемини": true, "гемини": true, "gemini": true}
	i := 0
	if gem[parts[0]] {
		i = 1
		for i < len(parts) && gem[parts[i]] {
			i++
		}
	} else if parts[0] == "gpt" || parts[0] == "джипити" {
		i = 1
	} else if parts[0] == "джи" && len(parts) >= 2 && parts[1] == "пи" {
		i = 2
		if i < len(parts) && parts[i] == "ти" {
			i++
		}
	} else {
		return false
	}
	for i < len(parts) && gem[parts[i]] {
		i++
	}
	return i < len(parts)
}

func wakeBlockReason(stateDir string) string {
	switch {
	case quasarRunning():
		return "native_owner"
	case !micEnabled():
		return "mic_unavailable"
	case !audioIdle() && !alarmActive(stateDir):
		return "audio_busy"
	default:
		return ""
	}
}

type wakeRequest struct {
	kind   string
	wav    []byte
	follow bool
}

type wakeInput struct {
	local   *spotter.Detector
	ringing bool
	allowed func() bool
	// Recheck hardware synchronously at handoff, even between guard ticks.
	confirm     func() bool
	stopCapture context.CancelFunc
}

func (c *client) runWakeServerWorker(parent context.Context, local *spotter.Detector) error {
	// Guard also runs during ASR and the turn, when no microphone frames arrive.
	ctx, cancel, err := muteGuard(parent, func() bool { return micEnabled() && !quasarRunning() })
	if err != nil {
		return err
	}
	defer cancel()
	ringing := alarmActive(c.cfg.StateDir)
	recCtx, stop := context.WithCancel(ctx)
	defer stop()
	rec := exec.CommandContext(recCtx, "/usr/bin/arecord", "-q", "-D", "default", "-t", "raw", "-f", "S16_LE", "-r", "48000", "-c", "6")
	raw, err := rec.StdoutPipe()
	if err != nil {
		return err
	}
	if err = rec.Start(); err != nil {
		return errors.New("wake capture unavailable")
	}
	if local == nil {
		c.wake.listener("server")
	} else {
		c.wake.listener("local_go")
	}
	input := wakeInput{
		local: local, ringing: ringing, stopCapture: stop,
		allowed: func() bool {
			return alarmActive(c.cfg.StateDir) == ringing && (ringing || audioIdle())
		},
		confirm: func() bool { return micEnabled() && !quasarRunning() },
	}
	req, err := c.readWake(ctx, raw, input)
	// Do not hold ALSA open while waiting for the response or playing it.
	stop()
	_ = rec.Wait()
	if err != nil {
		return err
	}
	if req.kind == "" {
		return nil
	}
	defer clear(req.wav)
	if ctx.Err() != nil || wakeBlockReason(c.cfg.StateDir) != "" || alarmActive(c.cfg.StateDir) {
		return nil
	}
	c.wake.listener("processing")
	if req.follow && !wakeFollowSpeechOK(ctx, c, req.wav) {
		c.wake.event("filtered")
		return nil
	}
	if ctx.Err() == nil && wakeBlockReason(c.cfg.StateDir) == "" && !alarmActive(c.cfg.StateDir) {
		if wakeTurn(ctx, c, req.wav, req.kind) {
			c.wake.event("played")
		} else {
			c.wake.event("turn_failed")
		}
	}
	return nil
}

// readWake returns at most one question. It never opens a new listening
// window after a reply. Idle VAD packets stay in memory on a local model.
func (c *client) readWake(ctx context.Context, raw io.Reader, src wakeInput) (wakeRequest, error) {
	var empty wakeRequest
	var mixer wakeMixer
	next := func() (wakeFrame, error) { return mixer.read(raw) }
	// The local detector never blocks on a remote wake check. Read directly
	// there, and for offline readers that cannot safely be interrupted.
	if live, ok := raw.(io.ReadCloser); ok && src.local == nil {
		var stop func()
		next, stop = bufferedWake(ctx, live, next)
		defer stop()
	}
	var seg wakeSegment
	defer seg.reset()
	if src.local != nil {
		src.local.Reset()
		defer src.local.Reset()
	}
	var listen *wakePhase
	defer func() { listen.stop() }()
	var deadline time.Time
	var questionKind string
	var separate bool
	var heard string
	afterName := 0
	quietLeft := 0
	canDispatch := func() bool {
		return ctx.Err() == nil && src.allowed() && (src.confirm == nil || src.confirm())
	}
	question := func() wakeRequest {
		if separate && seg.voiced < 12 {
			c.wake.event("no_question")
			return empty
		}
		if !canDispatch() {
			return empty
		}
		logInfof("wake question: kind=%s ms=%d separate=%t", questionKind, len(seg.pcm)/16, separate)
		return wakeRequest{kind: questionKind, wav: wavFromPCM16k(seg.pcm), follow: separate}
	}
	for {
		frame, err := next()
		if ctx.Err() != nil || !src.allowed() {
			return empty, nil
		}
		// The watchdog may have closed the pipe mid-word. Keep the bounded
		// question already spoken, but never send silence or a cancelled turn.
		if errors.Is(err, context.DeadlineExceeded) {
			return empty, err // stale backlog, not the capture watchdog
		}
		if questionKind != "" && (!frame.at.Before(deadline) || err != nil && !time.Now().Before(deadline)) {
			return question(), nil
		}
		if err != nil {
			return empty, errors.New("wake capture stopped")
		}
		speech := frame.speech
		// A rejected three-second prefix does not end continuous speech.
		// Keep only silence for pre-roll until the next real boundary.
		if quietLeft > 0 {
			if speech {
				quietLeft = wakeSilence
				continue
			}
			quietLeft--
		}
		// Limit an already activated question separately from the short wake
		// snippet. A stalled reader also has a wall-clock watchdog below.
		added, done := seg.add(frame.pcm[:], speech, questionKind != "" || heard != "" && afterName >= 20)
		if questionKind != "" {
			// A continuation keeps the original 300 ms phrase boundary, even
			// when the pause straddles the three-second recognition cutoff.
			if !done && (separate || seg.quiet < wakeSilence) {
				continue
			}
			if separate && seg.voiced < 12 {
				seg.reset()
				continue
			}
			return question(), nil
		}
		if src.local != nil && len(added) > 0 {
			// Latch the opening name. A later word in the request (e.g.
			// "пауза") must not replace the chosen assistant.
			if heard != "" {
				if speech {
					afterName++
				}
			} else {
				src.local.Push(added)
				hit := src.local.Result()
				if !src.ringing && seg.inNameWindow() && (hit.Kind == "gemini" || hit.Kind == "gpt") {
					heard = hit.Kind
					listen = startWakePhase(ctx, "LISTENING")
				}
				if src.ringing && (hit.Kind == "stop" || hit.Kind == "snooze") {
					done = true
				}
			}
		}
		if !done {
			continue
		}
		ms := len(seg.pcm) / 16
		var match wakeMatch
		if src.local != nil {
			hit := src.local.Result()
			match.Kind = hit.Kind
			if match.Kind == "gemini" || match.Kind == "gpt" {
				match.Kind = heard // empty if a name first appeared too late
			}
			logDebugf("wake local: class=%d score=%.4f threshold=%.4f ms=%d", hit.Class, hit.Score, hit.Threshold, ms)
			src.local.Reset()
		} else {
			if !canDispatch() {
				return empty, nil
			}
			wav := wavFromPCM16k(seg.pcm)
			checkCtx, cancel := context.WithTimeout(ctx, wakeCheckTimeout)
			var err error
			match, err = c.wakeCheck(checkCtx, wav, src.ringing)
			cancel()
			clear(wav)
			if err != nil && ctx.Err() == nil {
				c.wake.event("recognizer_failed")
				logWarnf("wake asr failed: %v", err)
			}
		}
		if !canDispatch() {
			return empty, nil
		}
		kind := match.Kind
		// An unverified keyword (local Go or server classifier) is not
		// a multi-word Vosk command. During a ring VAD also hears the
		// speaker: never require a quiet gap for stop or snooze there.
		if !src.ringing && match.Text == "" && (kind == "snooze" || kind == "resume") && !seg.shortCommand() {
			kind = ""
		}
		if kind != "" {
			logInfof("wake detected: kind=%s ms=%d", kind, ms)
		}
		if src.ringing || (kind != "gemini" && kind != "gpt") {
			// During a ring a name can never authorize a provider request.
			if cmd := wakeCommand(c.cfg.StateDir, kind, src.ringing); cmd != "" {
				if err := atomicWrite(filepath.Join(c.cfg.StateDir, "alarm-command"), []byte(cmd+"\n")); err != nil {
					return empty, errors.New("cannot queue alarm command")
				}
				c.wake.event("command")
				logInfof("wake command: %s", cmd)
				return empty, nil
			}
			if !src.ringing {
				quietLeft = wakeSilence - seg.quiet
			}
			listen.stop()
			listen = nil
			heard, afterName = "", 0
			seg.reset()
			continue
		}
		// Old classifiers supplied no timing. Keep their duration fallback
		// only when there is no transcript or explicit timing decision.
		direct := wakeHasExtraSpeech(match.Text) || (match.Text == "" && ms >= 1400)
		if match.HasQuestion != nil {
			direct = *match.HasQuestion
		}
		if src.local != nil {
			// Do not treat a long pronunciation plus pre-roll and trailing silence
			// as a question. Count new voiced frames after the name was detected.
			direct = afterName >= 20
		}
		if direct && (src.local != nil || len(seg.pcm) < wakeMaxUtt || seg.quiet >= wakeSilence) {
			logInfof("wake direct question: kind=%s ms=%d", kind, ms)
			return wakeRequest{kind: kind, wav: wavFromPCM16k(seg.pcm)}, nil
		}
		if heard == "" {
			listen = startWakePhase(ctx, "LISTENING")
		}
		c.wake.listener("listening")
		// If the recognizer confirmed the beginning of a longer, continuous
		// request, keep its prefix and drain the buffered tail just once.
		// Only a standalone name starts a fresh six-second question window.
		questionKind, separate = kind, !direct
		if separate {
			seg.reset()
		}
		remaining := time.Duration(wakeMaxFu-len(seg.pcm)) * time.Second / 16000
		deadline = frame.at.Add(remaining)
		watchdog := time.AfterFunc(time.Until(deadline), src.stopCapture)
		defer watchdog.Stop()
	}
}

func wakeCommand(dir, kind string, ringing bool) string {
	if ringing {
		if kind == "stop" || kind == "snooze" {
			return kind
		}
		return ""
	}
	// "stop" by itself never deletes a running timer or a future alarm.
	if kind != "snooze" && kind != "resume" {
		return ""
	}
	cache := loadCache(filepath.Join(dir, "alarms-cache.json"))
	if _, ok := timerTarget(cache, kind); !ok {
		return ""
	}
	if kind == "snooze" {
		return "pause"
	}
	return kind
}

func wakeServerLoop(parent context.Context, c *client) {
	// This local choice precedes model loading and every automatic capture,
	// including alarm keywords. It is not a hardware mute or a remote setting.
	if c.cfg.DisableWake {
		c.wake.listener("disabled")
		return
	}
	var local *spotter.Detector
	if c.cfg.LocalWakeModel != "" {
		var err error
		local, err = spotter.Load(c.cfg.LocalWakeModel)
		if err != nil {
			// Explicit local mode is a privacy boundary, not a server fallback.
			c.wake.listener("model_error")
			logErrorf("wake disabled: cannot load verified local model")
			return
		}
		logInfof("wake: local Go spotter")
	}
	for parent.Err() == nil {
		var delay time.Duration
		if reason := wakeBlockReason(c.cfg.StateDir); reason != "" {
			c.wake.listener(reason)
			delay = time.Second
		} else if err := c.runWakeServerWorker(parent, local); err != nil && parent.Err() == nil {
			c.wake.listener("capture_error")
			logWarnf("wake worker: %v", err)
			delay = 2 * time.Second
		}
		if delay > 0 {
			select {
			case <-parent.Done():
				return
			case <-time.After(delay):
			}
		}
	}
}
