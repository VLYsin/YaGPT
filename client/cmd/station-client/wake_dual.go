package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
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

func alarmActive(stateDir string) bool {
	_, e := os.Stat(filepath.Join(stateDir, "alarm-active"))
	return e == nil
}

// The standard daemon uses server VAD or the explicitly selected Go model.
func wakeLoop(parent context.Context, c *client) {
	wakeServerLoop(parent, c)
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
	if ctx.Err() != nil || !micEnabled() || quasarRunning() || alarmActive(c.cfg.StateDir) {
		return false
	}
	// Core handles provider retries. Do not retry a possibly executed tool here.
	logDebugf("wake turn request: kind=%s bytes=%d", kind, len(wav))
	tctx, cancel := context.WithTimeout(ctx, 24*time.Second)
	think := startWakePhase(tctx, "THINKING")
	// This is an addressed wake turn, not the talk CLI's dry run.
	reply, err := c.turnEngine(tctx, wav, true, kind)
	think.stop()
	cancel()
	defer clear(reply)
	if err != nil || !validWAV(reply, false) {
		if err == nil {
			err = errors.New("invalid reply WAV")
		}
		logWarnf("wake turn failed: kind=%s err=%v", kind, err)
		return false
	}
	if ctx.Err() != nil || !micEnabled() || !audioIdle() || quasarRunning() || alarmActive(c.cfg.StateDir) {
		logInfof("wake reply skipped: kind=%s", kind)
		return false
	}
	speechVol := categoryVolume(c.cfg.StateDir, "speech")
	pctx, pcancel := context.WithTimeout(ctx, 30*time.Second)
	defer pcancel()
	speak := startWakePhase(pctx, "SPEAKING")
	defer speak.stop()
	if err = playSpeechAtVolume(pctx, reply, speechVol); err != nil {
		logErrorf("wake reply play failed: kind=%s speech=%d err=%v", kind, speechVol, err)
		return false
	}
	logInfof("wake reply played: kind=%s bytes=%d speech=%d", kind, len(reply), speechVol)
	return true
}
