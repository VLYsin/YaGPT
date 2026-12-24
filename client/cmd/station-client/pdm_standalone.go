package main

// Dedicated Mini 2 audio path. Does not stop Quasar, touch ALSA configuration,
// or capture until an explicit foreground request and visible indicator.
import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const pdmRate = 48000
const pdmChannels = 8
const pdmTaps = 63

func standaloneReady() error {
	id, err := os.ReadFile("/proc/asound/card0/id")
	if err != nil || strings.TrimSpace(string(id)) != "AMLAUGESOUND" {
		return errors.New("standalone capture requires the verified Mini 2 ALSA card")
	}
	if !micEnabled() || !audioIdle() {
		return errors.New("microphone muted or playback busy")
	}
	// Fail closed on missing pidof, unknown status, or a running launcher.
	err = exec.Command("pidof", "quasar_launcher2", "maind").Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return errors.New("Quasar must be stopped before standalone capture")
	}
	for _, path := range []string{"/proc/asound/card0/pcm0c/sub0/status", "/proc/asound/card0/pcm1c/sub0/status"} {
		b, err := os.ReadFile(path)
		if err != nil || strings.TrimSpace(string(b)) != "closed" {
			return errors.New("native capture is occupied")
		}
	}
	return nil
}

// Fixed-size, windowed sinc anti-alias filter before decimation by 3.
// Select a single physical mic (channel 0), never sum unsynchronized channels.
func pdmCoeffs() [pdmTaps]float64 {
	var a [pdmTaps]float64
	const cutoff = 6900.0 / pdmRate
	var sum float64
	for i := range a {
		x := float64(i - (pdmTaps-1)/2)
		sinc := 2 * cutoff
		if x != 0 {
			sinc = math.Sin(2*math.Pi*cutoff*x) / (math.Pi * x)
		}
		w := 0.42 - 0.5*math.Cos(2*math.Pi*float64(i)/(pdmTaps-1)) + 0.08*math.Cos(4*math.Pi*float64(i)/(pdmTaps-1))
		a[i] = w * sinc
		sum += a[i]
	}
	for i := range a {
		a[i] /= sum
	}
	return a
}

func pdmToWAV(ctx context.Context, r io.Reader, frames int) ([]byte, error) {
	if frames < 3 || frames > 10*pdmRate || frames%3 != 0 {
		return nil, errors.New("invalid PDM duration")
	}
	const rate = 16000
	out := make([]byte, 44+frames/3*2)
	u := binary.LittleEndian
	copy(out, "RIFF")
	u.PutUint32(out[4:], uint32(len(out)-8))
	copy(out[8:], "WAVEfmt ")
	u.PutUint32(out[16:], 16)
	u.PutUint16(out[20:], 1)
	u.PutUint16(out[22:], 1)
	u.PutUint32(out[24:], rate)
	u.PutUint32(out[28:], rate*2)
	u.PutUint16(out[32:], 2)
	u.PutUint16(out[34:], 16)
	copy(out[36:], "data")
	u.PutUint32(out[40:], uint32(len(out)-44))
	coeff := pdmCoeffs()
	var ring [pdmTaps]float64
	var f [pdmChannels * 2]byte
	br := bufio.NewReaderSize(r, 32768)
	defer clear(ring[:])
	defer clear(f[:])
	fail := func(e error) ([]byte, error) { clear(out); return nil, e }
	for n := 0; n < frames; n++ {
		if n%256 == 0 && ctx.Err() != nil {
			return fail(ctx.Err())
		}
		if _, e := io.ReadFull(br, f[:]); e != nil {
			return fail(errors.New("PDM stream truncated"))
		}
		idx := n % pdmTaps
		ring[idx] = float64(int16(u.Uint16(f[:2])))
		if n%3 == 2 {
			var v float64
			for k, c := range coeff {
				v += c * ring[(idx-k+pdmTaps)%pdmTaps]
			}
			v = math.Max(-32768, math.Min(32767, math.Round(v)))
			u.PutUint16(out[44+n/3*2:], uint16(int16(v)))
		}
	}
	if ctx.Err() != nil {
		return fail(ctx.Err())
	}
	return out, nil
}

func recordStandalonePDM(ctx context.Context, seconds int) ([]byte, error) {
	if seconds < 1 || seconds > 10 {
		return nil, errors.New("invalid PDM duration")
	}
	if err := standaloneReady(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(seconds+3)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/arecord", "-q", "-D", "hw:0,1", "-t", "raw", "-f", "S16_LE", "-r", "48000", "-c", "8", "-d", fmt.Sprint(seconds))
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, errors.New("PDM capture unavailable")
	}
	b, err := pdmToWAV(ctx, pipe, seconds*pdmRate)
	if err != nil {
		cancel()
		_ = cmd.Wait()
		return nil, err
	}
	// Drain any tiny ALSA rounding tail, but never block beyond context timeout.
	_, err = io.Copy(io.Discard, io.LimitReader(pipe, 65536))
	if err != nil {
		cancel()
	}
	wait := cmd.Wait()
	if err != nil || wait != nil || ctx.Err() != nil || !micEnabled() {
		clear(b)
		return nil, errors.New("PDM capture cancelled or incomplete")
	}
	return b, nil
}

// Require a real DISPLAY_READY acknowledgement before opening the microphone;
// an indicator that exits or loses ownership cancels the recording.
func (i *phaseIndicator) recordWithReady(parent context.Context, seconds int) ([]byte, error) {
	if i == nil {
		return nil, errors.New("visible listening indicator required")
	}
	if err := atomicWrite(i.path, []byte("LISTENING\n")); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/data/opt/bin/yagpt-station-display", "phase", i.path, "LISTENING", "--ready")
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, errors.New("listening display unavailable")
	}
	ready := make(chan bool, 1)
	done := make(chan struct{})
	go func() {
		// Bounded acknowledgement. Display sends exactly one line and then returns on phase change.
		line, e := bufio.NewReader(io.LimitReader(stdout, 64)).ReadString('\n')
		ready <- e == nil && strings.TrimSpace(line) == "READY"
		_ = cmd.Wait()
		cancel()
		close(done)
	}()
	defer func() { cancel(); <-done }()
	select {
	case ok := <-ready:
		if !ok {
			return nil, errors.New("listening display not ready")
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(2 * time.Second):
		return nil, errors.New("listening display timed out")
	}
	return recordStandalonePDM(ctx, seconds)
}
