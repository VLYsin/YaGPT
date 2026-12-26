package esphomevoice

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"time"
)

// CommandAudio runs external commands for microphone capture and TTS playback.
// Commands are executed directly (no shell); arguments are whitespace-separated.
type CommandAudio struct {
	CaptureCommand  []string
	PlaybackCommand []string
}

// DefaultCommandAudio returns arecord/aplay pipelines for 16 kHz mono PCM.
func DefaultCommandAudio() CommandAudio {
	return CommandAudio{
		CaptureCommand:  []string{"/usr/bin/arecord", "-q", "-D", "default", "-t", "raw", "-f", "S16_LE", "-r", "16000", "-c", "1"},
		PlaybackCommand: []string{"/usr/bin/aplay", "-q", "-D", "default", "-t", "raw", "-f", "S16_LE", "-r", "16000", "-c", "1"},
	}
}

// ParseCommand splits a whitespace-separated command line into argv.
func ParseCommand(s string) []string {
	return strings.Fields(strings.TrimSpace(s))
}

func (a CommandAudio) OpenCapture(ctx context.Context) (io.ReadCloser, error) {
	if len(a.CaptureCommand) == 0 {
		return nil, errors.New("esphomevoice: capture command is empty")
	}
	cctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(cctx, a.CaptureCommand[0], a.CaptureCommand[1:]...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	// Do not Wait concurrently with reads from StdoutPipe: Wait closes the
	// descriptor and can discard buffered PCM on short captures.
	return &cmdReadCloser{rc: out, cancel: cancel, cmd: cmd}, nil
}

type cmdReadCloser struct {
	rc     io.ReadCloser
	cancel context.CancelFunc
	cmd    *exec.Cmd
}

func (c *cmdReadCloser) Read(p []byte) (int, error) { return c.rc.Read(p) }

func (c *cmdReadCloser) Close() error {
	c.cancel()
	_ = c.rc.Close()
	_ = c.cmd.Wait()
	return nil
}

func (a CommandAudio) OpenPlayback(ctx context.Context) (io.WriteCloser, error) {
	if len(a.PlaybackCommand) == 0 {
		return nil, errors.New("esphomevoice: playback command is empty")
	}
	cctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(cctx, a.PlaybackCommand[0], a.PlaybackCommand[1:]...)
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	return &cmdWriteCloser{w: in, cancel: cancel, done: done}, nil
}

type cmdWriteCloser struct {
	w      io.WriteCloser
	cancel context.CancelFunc
	done   chan struct{}
}

func (c *cmdWriteCloser) Write(p []byte) (int, error) { return c.w.Write(p) }

func (c *cmdWriteCloser) Close() error {
	// EOF lets aplay drain the last buffered frames. Immediate cancellation
	// can truncate a short response, even if the entire write succeeded.
	err := c.w.Close()
	defer c.cancel()
	select {
	case <-c.done:
		return err
	case <-time.After(2 * time.Second):
		return errors.New("esphomevoice: playback drain timed out")
	}
}
