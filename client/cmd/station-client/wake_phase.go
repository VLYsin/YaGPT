package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
)

// wakePhase runs the standard display indicator (LISTENING/THINKING/SPEAKING)
// while the station is handling one voice turn. The display owns the clock
// LED lease, so clock updates skip a tick while the phase is active.
type wakePhase struct {
	dir   string
	done  chan struct{}
	stopF func()
}

func startWakePhase(parent context.Context, phase string) *wakePhase {
	dir, e := os.MkdirTemp("/tmp", "yagpt-phase-")
	if e != nil {
		return nil
	}
	path := filepath.Join(dir, "phase")
	if atomicWrite(path, []byte(phase+"\n")) != nil {
		_ = os.RemoveAll(dir)
		return nil
	}
	ctx, cancel := context.WithCancel(parent)
	cmd := exec.CommandContext(ctx, stationDisplayBin, "phase", path, phase)
	if e := cmd.Start(); e != nil {
		cancel()
		_ = os.RemoveAll(dir)
		return nil
	}
	w := &wakePhase{dir: dir, done: make(chan struct{}), stopF: cancel}
	go func() {
		_ = cmd.Wait()
		_ = os.RemoveAll(dir)
		close(w.done)
	}()
	return w
}

func (w *wakePhase) stop() {
	if w == nil {
		return
	}
	w.stopF()
	<-w.done
}
