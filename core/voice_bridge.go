package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// voiceEngine is the only speech path. Local ASR/TTS is intentionally absent:
// audio is relayed to the official ChatGPT Voice running in the browser.
type voiceEngine interface {
	Exchange(ctx context.Context, wav []byte) ([]byte, error)
	Ready(ctx context.Context) bool
}

var (
	errVoiceBridgeUnavailable = errors.New("voice bridge is not configured")
	errVoiceBridgeTimeout     = errors.New("voice bridge timed out")
	errVoiceBridgeNoSpeech    = errors.New("voice bridge captured no speech")
)

const (
	bridgeRate       = 16000
	bridgeFrameBytes = 640 // 20 ms of PCM16 mono at 16 kHz
	bridgeOnsetRMS   = 350.0
	bridgeWaitOnset  = 30 * time.Second
	bridgeMaxSpeech  = 25 * time.Second
	bridgeSilence    = 1200 * time.Millisecond
	bridgeMinSpeech  = 200 * time.Millisecond
	bridgeMaxCapture = 8 << 20
	// Short wait for the dedicated browser to expose an active capture stream.
	bridgeBrowserWait = 1500 * time.Millisecond
)

type voiceBridge struct {
	enabled    bool
	inputSink  string
	outputSink string
}

func newVoiceBridge() *voiceBridge {
	b := &voiceBridge{
		enabled:    os.Getenv("YAGPT_VOICE_BRIDGE") == "1",
		inputSink:  envOr("YAGPT_VOICE_INPUT_SINK", "yagpt_voice_input"),
		outputSink: envOr("YAGPT_VOICE_OUTPUT_SINK", "yagpt_voice_output"),
	}
	return b
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func (b *voiceBridge) Ready(ctx context.Context) bool {
	if b == nil || !b.enabled {
		return false
	}
	c, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	sinks, e := exec.CommandContext(c, "pactl", "list", "short", "sinks").Output()
	if e != nil || !hasAudioName(sinks, b.inputSink) || !hasAudioName(sinks, b.outputSink) {
		return false
	}
	sources, e := exec.CommandContext(c, "pactl", "list", "short", "sources").Output()
	return e == nil && hasAudioName(sources, b.outputSink+".monitor")
}

func hasAudioName(out []byte, name string) bool {
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) >= 2 && f[1] == name {
			return true
		}
	}
	return false
}

// Exchange plays the station utterance into the virtual microphone used by the
// official ChatGPT Voice browser session and returns the synthesized reply.
func (b *voiceBridge) Exchange(ctx context.Context, wav []byte) ([]byte, error) {
	if b == nil || !b.enabled {
		return nil, errVoiceBridgeUnavailable
	}
	if validWav(wav, true) != nil {
		return nil, errWav
	}
	active, e := b.waitForBrowserAudio(ctx, bridgeBrowserWait)
	if e != nil {
		return nil, errors.Join(errVoiceBridgeUnavailable, e)
	}
	if !active {
		return nil, errors.Join(errVoiceBridgeUnavailable, errVoiceBridgeNoBrowser)
	}
	dir, e := os.MkdirTemp("", "voice-bridge-")
	if e != nil {
		return nil, errVoiceBridgeUnavailable
	}
	defer os.RemoveAll(dir)
	in := filepath.Join(dir, "input.wav")
	if e = os.WriteFile(in, wav, 0600); e != nil {
		return nil, errVoiceBridgeUnavailable
	}
	capCtx, cancelCapture := context.WithCancel(ctx)
	defer cancelCapture()
	type capResult struct {
		wav []byte
		err error
	}
	capCh := make(chan capResult, 1)
	go func() {
		wav, err := b.capture(capCtx)
		capCh <- capResult{wav, err}
	}()
	playCtx, playCancel := context.WithTimeout(ctx, 20*time.Second)
	defer playCancel()
	if out, e := exec.CommandContext(playCtx, "paplay", "--device="+b.inputSink, in).CombinedOutput(); e != nil {
		_ = out
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errVoiceBridgeUnavailable
	}
	select {
	case res := <-capCh:
		return res.wav, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type bridgeFrame struct {
	at   time.Time
	data []byte
}

func (b *voiceBridge) capture(ctx context.Context) ([]byte, error) {
	capCtx, cancel := context.WithTimeout(ctx, bridgeWaitOnset+bridgeMaxSpeech+bridgeSilence)
	defer cancel()
	cmd := exec.CommandContext(capCtx, "parec",
		"--device="+b.outputSink+".monitor",
		"--format=s16le", "--rate="+strconv.Itoa(bridgeRate), "--channels=1",
		"--raw", "--latency-msec=20")
	stdout, e := cmd.StdoutPipe()
	if e != nil {
		return nil, errVoiceBridgeUnavailable
	}
	if e = cmd.Start(); e != nil {
		return nil, errVoiceBridgeUnavailable
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()
	frames := make(chan bridgeFrame, 8)
	go func() {
		defer close(frames)
		buf := make([]byte, bridgeFrameBytes)
		for {
			if _, e := io.ReadFull(stdout, buf); e != nil {
				return
			}
			cp := make([]byte, len(buf))
			copy(cp, buf)
			fr := bridgeFrame{at: time.Now(), data: cp}
			select {
			case frames <- fr:
			default:
				select {
				case <-frames:
				default:
				}
				select {
				case frames <- fr:
				case <-capCtx.Done():
					return
				}
			}
		}
	}()

	onset := time.NewTimer(bridgeWaitOnset)
	defer onset.Stop()
	started := false
	var pending [][]byte
	speech := 0
	var pcm bytes.Buffer
	var lastVoice time.Time
	for {
		if capCtx.Err() != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if !started {
				return nil, errVoiceBridgeTimeout
			}
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-onset.C:
			if !started {
				return nil, errVoiceBridgeTimeout
			}
			break
		case fr, ok := <-frames:
			if !ok {
				if !started {
					return nil, errVoiceBridgeUnavailable
				}
				goto done
			}
			if time.Since(fr.at) > 120*time.Millisecond {
				continue
			}
			fd := fr.data
			loud := rms16(fd) >= bridgeOnsetRMS
			if !started {
				if loud {
					pending = append(pending, fd)
					if len(pending) >= 3 {
						started = true
						onset.Stop()
						for _, f := range pending {
							pcm.Write(f)
						}
						pending = nil
						speech = 60
						lastVoice = time.Now()
					}
				} else {
					pending = pending[:0]
				}
				continue
			}
			if pcm.Len()+len(fd) > bridgeMaxCapture {
				goto done
			}
			pcm.Write(fd)
			now := time.Now()
			if loud {
				lastVoice = now
				speech += 20
			}
			if speech >= int(bridgeMinSpeech/time.Millisecond) && now.Sub(lastVoice) >= bridgeSilence {
				goto done
			}
			if now.Sub(lastVoice) >= bridgeSilence && speech < int(bridgeMinSpeech/time.Millisecond) {
				started = false
				pending = pending[:0]
				pcm.Reset()
				speech = 0
				onset.Reset(bridgeWaitOnset)
			}
		}
	}
done:
	if pcm.Len() == 0 || speech < int(bridgeMinSpeech/time.Millisecond) {
		return nil, errVoiceBridgeNoSpeech
	}
	return encodePCMWAV(limitSpeechPCM(pcm.Bytes(), bridgeRate), bridgeRate), nil
}

func rms16(p []byte) float64 {
	n := len(p) / 2
	if n == 0 {
		return 0
	}
	var sum int64
	for i := 0; i+1 < len(p); i += 2 {
		v := int64(int16(binary.LittleEndian.Uint16(p[i:])))
		sum += v * v
	}
	return math.Sqrt(float64(sum) / float64(n))
}

func encodePCMWAV(pcm []byte, rate int) []byte {
	if len(pcm)%2 != 0 {
		pcm = pcm[:len(pcm)-1]
	}
	out := make([]byte, 44+len(pcm))
	copy(out, "RIFF")
	binary.LittleEndian.PutUint32(out[4:], uint32(len(out)-8))
	copy(out[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(out[16:], 16)
	binary.LittleEndian.PutUint16(out[20:], 1)
	binary.LittleEndian.PutUint16(out[22:], 1)
	binary.LittleEndian.PutUint32(out[24:], uint32(rate))
	binary.LittleEndian.PutUint32(out[28:], uint32(rate*2))
	binary.LittleEndian.PutUint16(out[32:], 2)
	binary.LittleEndian.PutUint16(out[34:], 16)
	copy(out[36:], "data")
	binary.LittleEndian.PutUint32(out[40:], uint32(len(pcm)))
	copy(out[44:], pcm)
	return out
}

func (s *core) voiceReady(ctx context.Context) bool {
	if s.voice == nil {
		return false
	}
	return s.voice.Ready(ctx)
}
