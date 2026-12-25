package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	wakeKWSBin   = "/data/opt/yagpt-kws-test/kws-dual-arm64"
	wakeModelDir = "/data/opt/yagpt-kws-test/ru-pruned-8"
	wakeDict     = "/data/opt/yagpt-kws-test/keywords-dual.dict"
	wakeKeyFile  = "/data/opt/yagpt-kws-test/keywords-dual.kws"
)

func quasarRunning() bool {
	procs, e := os.ReadDir("/proc")
	if e != nil {
		return false
	}
	for _, p := range procs {
		if !p.IsDir() {
			continue
		}
		name := p.Name()
		if name == "" || name[0] < '0' || name[0] > '9' {
			continue
		}
		exe, e := os.Readlink(filepath.Join("/proc", name, "exe"))
		if e != nil {
			continue
		}
		if strings.HasPrefix(exe, "/system/vendor/quasar/") {
			return true
		}
	}
	return false
}

func wakeFilesReady() bool {
	for _, p := range []string{wakeKWSBin, wakeDict, wakeKeyFile, wakeModelDir} {
		if _, e := os.Stat(p); e != nil {
			return false
		}
	}
	return true
}

func alarmActive(stateDir string) bool {
	_, e := os.Stat(filepath.Join(stateDir, "alarm-active"))
	return e == nil
}

// wakeLoop keeps the local two-phrase KWS trained only on PDM audio and routes
// recognized names to /turn?engine=gemini or /turn?engine=gpt. Nothing is sent
// to the cloud until one of the two local keyphrases is recognized.
func wakeLoop(parent context.Context, c *client) {
	wakeServerLoop(parent, c)
}

func runWakeWorker(parent context.Context, c *client) error {
	dir, e := os.MkdirTemp("/tmp", "yagpt-assistant-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	if e = os.Chmod(dir, 0700); e != nil {
		return e
	}
	if e = os.WriteFile(filepath.Join(dir, "enabled"), []byte("1\n"), 0600); e != nil {
		return e
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	rec := exec.CommandContext(ctx, "/usr/bin/arecord", "-q", "-D", "default", "-t", "raw", "-f", "S16_LE", "-r", "48000", "-c", "6")
	raw, e := rec.StdoutPipe()
	if e != nil {
		return e
	}
	if e = rec.Start(); e != nil {
		return errors.New("wake capture unavailable")
	}
	defer func() { cancel(); _ = rec.Wait() }()
	kws := exec.CommandContext(ctx, wakeKWSBin, "--standby", wakeModelDir, wakeDict, wakeKeyFile, dir)
	kws.Stdin = raw
	kws.Stdout = io.Discard
	kws.Stderr = io.Discard
	if e = kws.Start(); e != nil {
		return errors.New("wake recognizer unavailable")
	}
	done := make(chan error, 1)
	go func() { done <- kws.Wait() }()
	ticker := time.NewTicker(80 * time.Millisecond)
	defer ticker.Stop()
	wakeSeen := time.Now()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-done:
			if err == nil {
				return errors.New("wake recognizer stopped")
			}
			return errors.New("wake recognizer failed")
		case <-ticker.C:
			if quasarRunning() || !micEnabled() {
				return errors.New("native owner or mute")
			}
			if alarmActive(c.cfg.StateDir) {
				_ = os.WriteFile(filepath.Join(dir, "alarm"), []byte("1"), 0600)
			} else {
				_ = os.Remove(filepath.Join(dir, "alarm"))
			}
			wakePath := filepath.Join(dir, "wake")
			if wb, e := os.ReadFile(wakePath); e == nil {
				v := strings.TrimSpace(string(wb))
				if v == "stop" || v == "snooze" || v == "resume" {
					logInfof("wake command: %s", v)
					_ = os.Remove(wakePath)
					if alarmActive(c.cfg.StateDir) {
						_ = atomicWrite(filepath.Join(c.cfg.StateDir, "alarm-command"), []byte(v+"\n"))
					}
					wakeSeen = time.Now()
					continue
				}
			}
			if _, e := os.Stat(filepath.Join(dir, "wake")); e == nil {
				wakeSeen = time.Now()
			} else if time.Since(wakeSeen) > 8*time.Second {
				_ = os.Remove(filepath.Join(dir, "wake"))
				wakeSeen = time.Now()
			}
			reqPath := filepath.Join(dir, "request.wav")
			if _, e := os.Stat(reqPath); e != nil {
				continue
			}
			kind := "gpt"
			if b, e := os.ReadFile(filepath.Join(dir, "wake")); e == nil {
				if strings.TrimSpace(string(b)) == "gemini" {
					kind = "gemini"
				}
				_ = os.Remove(filepath.Join(dir, "wake"))
			}
			wav, e := os.ReadFile(reqPath)
			if e != nil || len(wav) > 1<<20 {
				_ = os.Remove(reqPath)
				continue
			}
			logInfof("wake detected: kind=%s bytes=%d", kind, len(wav))
			_ = os.WriteFile(filepath.Join(dir, "busy"), []byte("1"), 0600)
			_ = os.Remove(reqPath)
			wakeTurn(ctx, c, wav, kind)
			_ = os.Remove(filepath.Join(dir, "busy"))
			wakeSeen = time.Now()
		}
	}
}

func wakeTurn(ctx context.Context, c *client, wav []byte, kind string) bool {
	unlock, e := audioLock(c.cfg.StateDir)
	if e != nil {
		return false
	}
	defer unlock()
	if !audioIdle() {
		return false
	}
	// Core retries Gemini Live internally (with a short first-event timeout), so
	// the station performs a single turn request; 24s bounds the whole exchange.
	attempts := 1
	var reply []byte
	var lastErr error
	for i := 0; i < attempts && ctx.Err() == nil; i++ {
		logDebugf("wake turn request: kind=%s bytes=%d attempt=%d", kind, len(wav), i+1)
		tctx, cancel := context.WithTimeout(ctx, 24*time.Second)
		think := startWakePhase(tctx, "THINKING")
		reply, e = c.turnEngine(tctx, wav, false, kind)
		think.stop()
		cancel()
		if e == nil && validWAV(reply, false) {
			lastErr = nil
			break
		}
		lastErr = e
		if e == nil {
			lastErr = errors.New("invalid reply WAV")
		}
		clear(reply)
		reply = nil
		if i+1 < attempts {
			logWarnf("wake turn retry: kind=%s err=%v", kind, lastErr)
			time.Sleep(800 * time.Millisecond)
		}
	}
	if lastErr != nil || !validWAV(reply, false) {
		logWarnf("wake turn failed: kind=%s err=%v", kind, lastErr)
		return false
	}
	if micEnabled() && audioIdle() {
		speechVol := categoryVolume(c.cfg.StateDir, "speech")
		pctx, pcancel := context.WithTimeout(ctx, 30*time.Second)
		defer pcancel()
		speak := startWakePhase(pctx, "SPEAKING")
		pe := playSpeechAtVolume(pctx, reply, speechVol)
		speak.stop()
		if pe != nil {
			logWarnf("wake reply play failed: kind=%s speech=%d err=%v", kind, speechVol, pe)
		} else {
			logInfof("wake reply played: kind=%s bytes=%d speech=%d", kind, len(reply), speechVol)
		}
	} else {
		logInfof("wake reply skipped: kind=%s mic=%v idle=%v", kind, micEnabled(), audioIdle())
	}
	clear(reply)
	return true
}
