package main

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// voiceBridgeProbe checks the virtual microphone route end to end without the
// browser: a short tone is played into the input sink and captured from the
// virtual microphone. It never asks ChatGPT a question and changes no devices.
func (s *core) voiceBridgeProbe(w http.ResponseWriter, r *http.Request) {
	s.work(w, r, func(ctx context.Context) {
		engine, ok := s.bridgeDiagnosticEngine(w, r)
		if !ok {
			return
		}
		b, _ := engine.(*voiceBridge)
		if b == nil || !b.enabled {
			respond(w, 200, map[string]any{"ok": false, "enabled": false, "error": "voice_bridge_disabled"})
			return
		}
		out := map[string]any{"enabled": true}
		for k, v := range b.browserStatus(ctx) {
			out[k] = v
		}
		route, err := b.probeRoute(ctx)
		out["microphone_route_ok"] = route.OK
		out["peak_rms"] = math.Round(route.PeakRMS)
		if route.Source != "" {
			out["input_source"] = route.Source
		}
		if err != nil {
			out["route_error"] = safeBridgeError(err)
		}
		active, _ := out["browser_capture"].(bool)
		out["ok"] = route.OK && active
		respond(w, 200, out)
	})
}

type routeProbe struct {
	OK      bool
	PeakRMS float64
	Source  string
}

// probeTonePCM is a 440 Hz sine at about 37% full scale, mono PCM16.
func probeTonePCM(rate, ms int) []byte {
	n := rate * ms / 1000
	out := make([]byte, n*2)
	for i := 0; i < n; i++ {
		v := int16(12000 * math.Sin(2*math.Pi*440*float64(i)/float64(rate)))
		out[i*2] = byte(v)
		out[i*2+1] = byte(v >> 8)
	}
	return out
}

// probeVerdict turns captured PCM into a route result using the same RMS and
// onset threshold as the bridge capture path.
func probeVerdict(source string, pcm []byte) routeProbe {
	res := routeProbe{Source: source}
	for off := 0; off+bridgeFrameBytes <= len(pcm); off += bridgeFrameBytes {
		if rms := rms16(pcm[off : off+bridgeFrameBytes]); rms > res.PeakRMS {
			res.PeakRMS = rms
		}
	}
	res.OK = res.PeakRMS >= bridgeOnsetRMS
	return res
}

func captureSourceFor(ctx context.Context, b *voiceBridge) (string, error) {
	out, err := runPactl("list", "short", "sources")
	if err != nil {
		return "", err
	}
	// Prefer the remap source; fall back to the null-sink monitor.
	if hasAudioName(out, b.inputSink+"_mic") {
		return b.inputSink + "_mic", nil
	}
	if hasAudioName(out, b.inputSink+".monitor") {
		return b.inputSink + ".monitor", nil
	}
	return "", errors.New("voice bridge: виртуальный микрофон не найден")
}

func (b *voiceBridge) probeRoute(ctx context.Context) (routeProbe, error) {
	source, err := captureSourceFor(ctx, b)
	if err != nil {
		return routeProbe{}, err
	}
	dir, err := os.MkdirTemp("", "voice-probe-")
	if err != nil {
		return routeProbe{}, err
	}
	defer os.RemoveAll(dir)
	tone := filepath.Join(dir, "tone.wav")
	wav := encodePCMWAV(probeTonePCM(bridgeRate, 400), bridgeRate)
	if err = os.WriteFile(tone, wav, 0600); err != nil {
		return routeProbe{}, err
	}
	// Keep the synthetic tone away from an active ChatGPT call; restore afterwards.
	muted := b.muteBrowserStreams()
	if muted == nil {
		return routeProbe{}, errors.New("voice bridge: не удалось изолировать тестовый сигнал")
	}
	defer unmuteBrowserStreams(muted)
	capCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	capture := func(c context.Context) ([]byte, error) {
		cmd := exec.CommandContext(c, "parec",
			"--device="+source, "--format=s16le", "--rate=16000", "--channels=1",
			"--raw", "--latency-msec=20")
		stdout, e := cmd.StdoutPipe()
		if e != nil {
			return nil, e
		}
		if e = cmd.Start(); e != nil {
			return nil, e
		}
		defer func() {
			cancel()
			_ = cmd.Wait()
		}()
		buf := make([]byte, bridgeRate*2*12/10)
		_, e = io.ReadFull(stdout, buf)
		return buf, e
	}
	play := func(c context.Context) error {
		return exec.CommandContext(c, "paplay", "--device="+b.inputSink, tone).Run()
	}
	capCh := make(chan []byte, 1)
	errCh := make(chan error, 1)
	go func() {
		pcm, e := capture(capCtx)
		if e != nil {
			errCh <- e
			return
		}
		capCh <- pcm
	}()
	select {
	case <-time.After(150 * time.Millisecond):
	case <-ctx.Done():
		return routeProbe{}, ctx.Err()
	}
	if e := play(capCtx); e != nil && ctx.Err() == nil {
		return routeProbe{}, errors.New("voice bridge: не удалось подать тестовый сигнал")
	}
	select {
	case pcm := <-capCh:
		return probeVerdict(source, pcm), nil
	case e := <-errCh:
		return routeProbe{}, e
	case <-ctx.Done():
		return routeProbe{}, ctx.Err()
	}
}
