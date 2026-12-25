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
)

const (
	wakeBlockIn   = 480 // 10 ms of 48 kHz PDM input
	wakeBlockOut  = 160 // 10 ms of 16 kHz mono
	wakePreRoll   = 30  // 300 ms before speech onset
	wakeSilence   = 30  // 300 ms trailing silence ends an utterance
	wakeMaxUtt    = 48000
	wakeMaxFu     = 16000 * 6
	wakeFollowSec = 6 * time.Second
)

func (c *client) wakeCheck(ctx context.Context, wav []byte) (string, string, error) {
	raw, _, e := c.requestFull(ctx, "POST", "/wake-check", "audio/wav", wav, 4096)
	if e != nil {
		return "", "", e
	}
	var out struct {
		Text string `json:"text"`
		Kind string `json:"kind"`
	}
	if json.Unmarshal(raw, &out) != nil {
		return "", "", errors.New("invalid wake response")
	}
	return out.Text, out.Kind, nil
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
		return true
	}
	n := wakeLetters(text)
	if len([]rune(n)) < 2 {
		logDebugf("wake follow-up ignored: empty transcript")
		return false
	}
	for _, bad := range []string{"субтитр", "корректор", "редактор", "телефонныйзвонок", "аплодисмент"} {
		if strings.Contains(n, bad) {
			logDebugf("wake follow-up ignored: %q", text)
			return false
		}
	}
	switch n {
	case "музыка", "музыкамузыка", "спокойнаямузыка", "музыкамузыкамузыка":
		logDebugf("wake follow-up ignored: %q", text)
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

func wakeBlocked(stateDir string) bool {
	return quasarRunning() || !micEnabled() || (!audioIdle() && !alarmActive(stateDir))
}

// runWakeServerWorker captures the PDM microphone, selects the loudest lane,
// downsamples to 16 kHz mono, trims utterances with a simple VAD and sends
// only those short fragments to Core for Vosk keyword recognition. Audio is
// never stored; the recognizer returns a keyword text and kind.
func runWakeServerWorker(parent context.Context, c *client) error {
	engine := ""
	var convStart time.Time
	turns := 0
	for parent.Err() == nil {
		next, e := captureWorker(parent, c, engine)
		if e != nil {
			return e
		}
		if next == "" {
			return nil
		}
		if convStart.IsZero() {
			convStart = time.Now()
		}
		turns++
		// Cap a continuous conversation: silence stops it earlier, but a noisy
		// room must not keep the microphone listening indefinitely.
		if turns > 4 || time.Since(convStart) > 60*time.Second {
			return nil
		}
		engine = next
	}
	return nil
}

func captureWorker(parent context.Context, c *client, startEngine string) (string, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	rec := exec.CommandContext(ctx, "/usr/bin/arecord", "-q", "-D", "default", "-t", "raw", "-f", "S16_LE", "-r", "48000", "-c", "6")
	raw, e := rec.StdoutPipe()
	if e != nil {
		return "", e
	}
	if e = rec.Start(); e != nil {
		return "", errors.New("wake capture unavailable")
	}
	defer func() { cancel(); _ = rec.Wait() }()

	in := make([]byte, wakeBlockIn*6*2)
	out := make([]int16, wakeBlockOut)
	var energy [4]uint64
	chosen, candidate, streak := 0, 0, 0

	pre := make([][]int16, 0, wakePreRoll)
	var utt []int16
	speaking := false
	silence := 0

	followup := false
	followupKind := ""
	var followupDeadline time.Time
	var fu []int16
	fuSpeech, fuSilence := 0, 0

	// Only a wake word starts a new turn; after a reply the station must not keep listening.
	convMode := false
	convKind := startEngine
	convDeadline := time.Now().Add(6 * time.Second)
	var conv []int16
	convSpeech, convSilence := 0, 0
	var listenPhase *wakePhase
	stopListen := func() {
		if listenPhase != nil {
			listenPhase.stop()
			listenPhase = nil
		}
	}
	defer stopListen()
	if convMode {
		listenPhase = startWakePhase(ctx, "LISTENING")
	}

	reset := func() {
		pre = pre[:0]
		utt = nil
		speaking = false
		silence = 0
		followup = false
		fu = nil
		fuSpeech, fuSilence = 0, 0
		conv = nil
		convSpeech, convSilence = 0, 0
	}

	for {
		if _, e := io.ReadFull(raw, in); e != nil {
			return "", errors.New("wake capture stopped")
		}
		if wakeBlocked(c.cfg.StateDir) {
			reset()
			continue
		}
		for ch := 0; ch < 4; ch++ {
			var sum uint64
			for j := 0; j < wakeBlockIn; j++ {
				v := int16(binary.LittleEndian.Uint16(in[(j*6+ch)*2:]))
				sum += uint64(int64(v) * int64(v))
			}
			energy[ch] = (energy[ch]*9 + sum) / 10
		}
		top := chosen
		for ch := 0; ch < 4; ch++ {
			if energy[ch] > energy[top] {
				top = ch
			}
		}
		if top != chosen && energy[top] > energy[chosen]+energy[chosen]/2 {
			if top == candidate {
				streak++
			} else {
				candidate, streak = top, 1
			}
			if streak >= 10 {
				chosen, streak = top, 0
			}
		} else {
			streak = 0
		}
		var peak int
		var absSum int
		for j := 0; j < wakeBlockOut; j++ {
			var s int32
			for i := 0; i < 3; i++ {
				s += int32(int16(binary.LittleEndian.Uint16(in[(j*3+i)*6*2+chosen*2:])))
			}
			v := int16(s / 3)
			out[j] = v
			a := int(v)
			if a < 0 {
				a = -a
			}
			absSum += a
			if a > peak {
				peak = a
			}
		}
		speech := absSum/wakeBlockOut > 60 && peak > 200

		if convMode {
			if convSpeech == 0 {
				if !speech {
					block := make([]int16, wakeBlockOut)
					copy(block, out)
					pre = append(pre, block)
					if len(pre) > wakePreRoll {
						pre = pre[1:]
					}
					if time.Now().After(convDeadline) {
						return "", nil
					}
					continue
				}
				for _, b := range pre {
					conv = append(conv, b...)
				}
				pre = pre[:0]
			}
			conv = append(conv, out...)
			if speech {
				convSpeech++
				convSilence = 0
			} else {
				convSilence++
			}
			if (convSpeech >= 12 && convSilence >= 45) || time.Now().After(convDeadline) || len(conv) >= wakeMaxFu {
				if convSpeech >= 12 {
					stopListen()
					wav := wavFromPCM16k(conv)
					logInfof("wake conversation question: kind=%s ms=%d", convKind, len(conv)*1000/16000)
					if !wakeFollowSpeechOK(ctx, c, wav) {
						conv = nil
						convSpeech, convSilence = 0, 0
						pre = pre[:0]
						convDeadline = time.Now().Add(3 * time.Second)
						listenPhase = startWakePhase(ctx, "LISTENING")
						continue
					}
					if !wakeTurn(ctx, c, wav, convKind) {
						return "", nil
					}
					return convKind, nil
				}
				return "", nil
			}
			continue
		}

		if followup {
			if fuSpeech == 0 && !speech {
				block := make([]int16, wakeBlockOut)
				copy(block, out)
				pre = append(pre, block)
				if len(pre) > wakePreRoll {
					pre = pre[1:]
				}
				if time.Now().After(followupDeadline) {
					return "", nil
				}
				continue
			}
			if fuSpeech == 0 {
				for _, b := range pre {
					fu = append(fu, b...)
				}
				pre = pre[:0]
			}
			fu = append(fu, out...)
			if speech {
				fuSpeech++
				fuSilence = 0
			} else {
				fuSilence++
			}
			if (fuSpeech >= 12 && fuSilence >= 45) || time.Now().After(followupDeadline) || len(fu) >= wakeMaxFu {
				if fuSpeech >= 12 {
					stopListen()
					wav := wavFromPCM16k(fu)
					logInfof("wake question: kind=%s ms=%d", followupKind, len(fu)*1000/16000)
					if !wakeFollowSpeechOK(ctx, c, wav) {
						fu = nil
						fuSpeech, fuSilence = 0, 0
						pre = pre[:0]
						followupDeadline = time.Now().Add(3 * time.Second)
						listenPhase = startWakePhase(ctx, "LISTENING")
						continue
					}
					if !wakeTurn(ctx, c, wav, followupKind) {
						return "", nil
					}
					return "", nil
				}
				followup = false
				fu = nil
				fuSpeech, fuSilence = 0, 0
				stopListen()
			}
			continue
		}

		if !speaking {
			block := make([]int16, wakeBlockOut)
			copy(block, out)
			pre = append(pre, block)
			if len(pre) > wakePreRoll {
				pre = pre[1:]
			}
			if speech {
				speaking = true
				silence = 0
				for _, b := range pre {
					utt = append(utt, b...)
				}
				pre = pre[:0]
			}
			continue
		}

		utt = append(utt, out...)
		if speech {
			silence = 0
		} else {
			silence++
		}
		if silence < wakeSilence && len(utt) < wakeMaxUtt {
			continue
		}
		wav := wavFromPCM16k(utt)
		ms := len(utt) * 1000 / 16000
		utt = nil
		speaking = false
		silence = 0
		if ms < 200 {
			continue
		}
		cctx, ccancel := context.WithTimeout(ctx, 8*time.Second)
		text, kind, e := c.wakeCheck(cctx, wav)
		ccancel()
		if e != nil {
			logWarnf("wake asr failed: %v", e)
			continue
		}
		if kind == "" {
			if text != "" {
				logDebugf("wake asr ignored: %q", text)
			}
			continue
		}
		logInfof("wake asr text=%q kind=%s ms=%d", text, kind, ms)
		if kind == "cancel" {
			// "стоп" without "будильник/таймер" stops the dialog/listening, never an alarm.
			logInfof("wake command: cancel (dialog stopped)")
			followup = false
			fu = nil
			fuSpeech, fuSilence = 0, 0
			conv = nil
			convSpeech, convSilence = 0, 0
			stopListen()
			continue
		}
		if kind == "stop" && !alarmActive(c.cfg.StateDir) {
			// TFLite command spotter maps its stop class to "stop"; without a ringing
			// alarm/timer it means stopping the dialog/listening, not an alarm.
			logInfof("wake command: cancel (dialog stopped)")
			followup = false
			fu = nil
			fuSpeech, fuSilence = 0, 0
			conv = nil
			convSpeech, convSilence = 0, 0
			stopListen()
			continue
		}
		if kind != "stop" && kind != "snooze" && kind != "resume" {
			stopListen()
			listenPhase = startWakePhase(ctx, "LISTENING")
		}
		if kind == "stop" || kind == "snooze" || kind == "resume" {
			logInfof("wake command: %s", kind)
			if alarmActive(c.cfg.StateDir) {
				_ = atomicWrite(filepath.Join(c.cfg.StateDir, "alarm-command"), []byte(kind+"\n"))
			} else {
				logDebugf("wake command: %s ignored (no active alarm/timer)", kind)
			}
			continue
		}
		// A longer utterance, or one where Vosk heard extra speech after the name,
		// already contains the question.
		if ms >= 2200 || (ms >= 1200 && wakeHasExtraSpeech(text)) || (text == "" && ms >= 1400) {
			logInfof("wake direct question: kind=%s ms=%d", kind, ms)
			stopListen()
			if !wakeTurn(ctx, c, wav, kind) {
				return "", nil
			}
			return "", nil
		}
		followup = true
		followupKind = kind
		followupDeadline = time.Now().Add(wakeFollowSec)
		fu = nil
		fuSpeech, fuSilence = 0, 0
	}
}

func wakeServerLoop(parent context.Context, c *client) {
	for parent.Err() == nil {
		if wakeBlocked(c.cfg.StateDir) {
			time.Sleep(time.Second)
			continue
		}
		if e := runWakeServerWorker(parent, c); e != nil && parent.Err() == nil {
			time.Sleep(2 * time.Second)
		}
	}
}
