package main

// Temporary opt-in local keyword experiment. No ambient audio goes to Core.
// The decoder and its acoustic model must be supplied in the private tmpfs trial directory.
// It is NEVER started by serve or at boot.
import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const gptTrialDir = "/tmp/yagpt-gpt-trial"
const gptPhrase = "gee pee tee"

func isGPTWakeEvent(line []byte) bool {
	var event struct {
		Text string `json:"t"`
	}
	return len(line) <= 8192 && json.Unmarshal(line, &event) == nil && strings.TrimSpace(strings.ToLower(event.Text)) == gptPhrase
}

func localGPTWake(parent context.Context, c *client, seconds int) error {
	if err := standaloneReady(); err != nil {
		return err
	}
	unlock, err := audioLock(c.cfg.StateDir)
	if err != nil {
		return err
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(parent, time.Duration(seconds)*time.Second)
	defer cancel()
	ctx, muteCancel, err := muteGuard(ctx, micEnabled)
	if err != nil {
		return err
	}
	defer muteCancel()
	path := filepath.Join(gptTrialDir, "pocketsphinx")
	ps := exec.CommandContext(ctx, path, "-hmm", filepath.Join(gptTrialDir, "model"), "-dict", filepath.Join(gptTrialDir, "gpt.dict"), "-keyphrase", gptPhrase, "-kws_threshold", "1e-35", "-kws_delay", "0", "-loglevel", "ERROR", "live", "-")
	input, err := ps.StdinPipe()
	if err != nil {
		return err
	}
	output, err := ps.StdoutPipe()
	if err != nil {
		return err
	}
	if err = ps.Start(); err != nil {
		return errors.New("local GPT recognizer unavailable")
	}
	defer func() { cancel(); _ = input.Close(); _ = ps.Wait() }()
	rec := exec.CommandContext(ctx, "/usr/bin/arecord", "-q", "-D", "hw:0,1", "-t", "raw", "-f", "S16_LE", "-r", "48000", "-c", "8")
	raw, err := rec.StdoutPipe()
	if err != nil {
		return err
	}
	if err = rec.Start(); err != nil {
		return errors.New("local PDM capture unavailable")
	}
	defer func() { cancel(); _ = rec.Wait() }()
	hit := make(chan bool, 1)
	go func() {
		sc := bufio.NewScanner(output)
		sc.Buffer(make([]byte, 1024), 8192)
		for sc.Scan() {
			if isGPTWakeEvent(sc.Bytes()) {
				hit <- true
				return
			}
		}
		hit <- false
	}()
	feedDone := make(chan error, 1)
	go func() {
		const frames = pdmRate / 4
		b := make([]byte, frames*pdmChannels*2)
		defer clear(b)
		for ctx.Err() == nil {
			if _, e := io.ReadFull(raw, b); e != nil {
				feedDone <- e
				return
			}
			w, e := pdmToWAV(ctx, bytes.NewReader(b), frames)
			clear(b)
			if e != nil {
				feedDone <- e
				return
			}
			_, e = input.Write(w[44:])
			clear(w)
			if e != nil {
				feedDone <- e
				return
			}
		}
		feedDone <- ctx.Err()
	}()
	fmt.Println("GPT_WAKE_READY")
	select {
	case yes := <-hit:
		if !yes {
			return errors.New("local GPT recognizer stopped")
		}
		if !micEnabled() {
			return errors.New("microphone muted")
		}
		fmt.Println("GPT_WAKE_MATCH")
		return nil
	case <-feedDone:
		return errors.New("local microphone stream ended")
	case <-ctx.Done():
		return errors.New("GPT wake window expired or muted")
	}
}

func runGPTWakeTrial(ctx context.Context, c *client, args []string) error {
	f := flag.NewFlagSet("wake-gpt-trial", flag.ContinueOnError)
	seconds := f.Int("seconds", 90, "bounded local wake window, seconds")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || *seconds < 10 || *seconds > 120 || os.Geteuid() != 0 {
		return errors.New("explicit root-only GPT trial, 10–120 seconds")
	}
	// Live test must remain entirely local and cannot fall back to a real AI provider.
	h, err := c.status(ctx)
	if err != nil || h.Provider != "mock" {
		return errors.New("mock provider and healthy Core required")
	}
	if err = localGPTWake(ctx, c, *seconds); err != nil {
		return err
	}
	// Capture a NEW question only after the local keyword matched. Existing talk
	// path requires the visible READY handshake and physical microphone mute guard.
	return runTalk(ctx, c, []string{"--standalone-pdm", "--record", "--indicator", "--seconds", "6", "--play"})
}
