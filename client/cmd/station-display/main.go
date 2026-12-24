package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const liveRoot = "/sys/class/leds"
const liveMute = "/sys/class/gpio/gpio414/value"

type led struct {
	path         string
	before, last int
}

func get(path string) (int, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return 0, e
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}
func set(path string, v int) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteString(strconv.Itoa(v) + "\n")
	ce := f.Close()
	if err == nil {
		return ce
	}
	return err
}
func phaseMatches(path, expected string) bool {
	// The caller-owned directory must be private. Pin it before opening the
	// final component so a path replacement cannot redirect the second open.
	parent := filepath.Dir(path)
	resolved, e := filepath.EvalSymlinks(parent)
	if e != nil || resolved != parent {
		return false
	}
	fd, e := syscall.Open(parent, syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_DIRECTORY|syscall.O_RDONLY, 0)
	if e != nil {
		return false
	}
	defer syscall.Close(fd)
	var ds syscall.Stat_t
	if syscall.Fstat(fd, &ds) != nil || ds.Uid != uint32(os.Geteuid()) || ds.Mode&0777 != 0700 {
		return false
	}
	raw, e := syscall.Openat(fd, filepath.Base(path), syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return false
	}
	f := os.NewFile(uintptr(raw), path)
	if e != nil {
		return false
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || st.Size() > 32 {
		return false
	}
	b, e := io.ReadAll(io.LimitReader(f, 33))
	return e == nil && len(b) <= 32 && strings.TrimSpace(string(b)) == expected
}
func validPath(p string) bool {
	if filepath.Clean(p) != p {
		return false
	}
	return p == "/tmp/yagpt-wake/phase" || (strings.HasPrefix(p, "/tmp/yagpt-assistant-") || strings.HasPrefix(p, "/tmp/yagpt-phase-")) && filepath.Base(p) == "phase" && filepath.Dir(filepath.Dir(p)) == "/tmp"
}
func micEnabled(mute string) bool {
	dir, e := os.ReadFile(filepath.Join(filepath.Dir(mute), "direction"))
	if e != nil || strings.TrimSpace(string(dir)) != "in" {
		return false
	}
	b, e := os.ReadFile(mute)
	return e == nil && strings.TrimSpace(string(b)) == "1"
}
func level(pos, frame int) int { return []int{1, 2, 3, 2, 1, 1, 2, 3}[(pos+frame)%8] }
func frameValue(seg byte, pos, frame, brightness int) int {
	// Four columns of three horizontal dashes: middle only, middle+bottom, all.
	n := level(pos, frame)
	if seg == 'G' || (seg == 'D' && n >= 2) || (seg == 'A' && n >= 3) {
		return brightness
	}
	return 0
}
func preview(ctx context.Context, root, mute, phasePath, expected string, number int, notify ...io.Writer) error {
	if !micEnabled(mute) {
		return fmt.Errorf("mute active or unknown")
	}
	leds := make([]led, 0, 28)
	brightness := 0
	for seg := byte('A'); seg <= 'G'; seg++ {
		for pos := 1; pos <= 4; pos++ {
			p := filepath.Join(root, fmt.Sprintf("mini2:white:clock%c%d", seg, pos), "brightness")
			v, e := get(p)
			if e != nil {
				return e
			}
			if v > brightness {
				brightness = v
			}
			leds = append(leds, led{p, v, v})
		}
	}
	var aux []led
	if expected != "" {
		for _, n := range []string{"DEGREE", "MINUS", "PLUS1", "PLUS2", "PLUS3", "PLUS4"} {
			p := filepath.Join(root, "mini2:white:clock"+n, "brightness")
			v, e := get(p)
			if e != nil {
				continue
			}
			aux = append(aux, led{p, v, v})
		}
	}
	if brightness == 0 {
		return fmt.Errorf("clock disabled or unavailable; respecting display preference")
	}
	if brightness < 80 {
		brightness = 80
	}
	if brightness > 130 {
		brightness = 130
	}
	defer func() {
		// Restore only values still belonging to our animation. Never overwrite
		// changes made meanwhile by the native display controller.
		for _, l := range append(append([]led{}, leds...), aux...) {
			v, e := get(l.path)
			if e == nil && v == l.last && v != l.before {
				_ = set(l.path, l.before)
			}
		}
	}()
	frames := 16
	if phasePath != "" {
		frames = 900
	}
	ticker := time.NewTicker(160 * time.Millisecond)
	defer ticker.Stop()
	start := time.Now()
	for f := 0; f < frames; f++ {
		if phasePath != "" {
			if !phaseMatches(phasePath, expected) {
				if len(notify) > 0 {
					return fmt.Errorf("listening phase not active")
				}
				return nil
			}
		}
		if !micEnabled(mute) {
			return fmt.Errorf("mute active; indicator stopped")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		for _, l := range leds {
			v, e := get(l.path)
			if e != nil || v != l.last {
				return fmt.Errorf("native display updated; indicator yielded")
			}
		}
		for j := range leds {
			seg := byte('A' + j/4)
			pos := j % 4
			v := frameValue(seg, pos, f, brightness)
			switch expected {
			case "THINKING":
				v = 0
				if seg == 'G' && pos == f%4 {
					v = brightness
				}
			case "SPEAKING":
				v = frameValue(seg, pos, f*2, brightness)
			}
			if expected == "ALARM" || expected == "OFFLINE" || expected == "ERROR" || expected == "volume" || expected == "timer" {
				masks := glyphs(expected, number, int(time.Since(start)/time.Second), f)
				v = 0
				if masks[pos]&(1<<(seg-'A')) != 0 {
					v = brightness
				}
			}
			if leds[j].last != v {
				if got, e := get(leds[j].path); e != nil || got != leds[j].last {
					return fmt.Errorf("native display updated; indicator yielded")
				}
				if e := set(leds[j].path, v); e != nil {
					return e
				}
				leds[j].last = v
			}
		}
		for j := range aux {
			if aux[j].last != 0 {
				if got, e := get(aux[j].path); e != nil || got != aux[j].last {
					return fmt.Errorf("native display updated; indicator yielded")
				}
				if e := set(aux[j].path, 0); e != nil {
					return e
				}
				aux[j].last = 0
			}
		}
		if f == 0 && len(notify) > 0 {
			for _, l := range leds {
				v, e := get(l.path)
				if e != nil || v != l.last {
					return fmt.Errorf("first display frame not verified")
				}
			}
			if ctx.Err() != nil || !micEnabled(mute) || !phaseMatches(phasePath, expected) {
				return fmt.Errorf("indicator unavailable")
			}
			if _, e := io.WriteString(notify[0], "READY\n"); e != nil {
				return e
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
	return nil
}

var digits = [10]byte{0x3f, 6, 0x5b, 0x4f, 0x66, 0x6d, 0x7d, 7, 0x7f, 0x6f}

func glyphs(mode string, n, elapsed, frame int) [4]byte {
	switch mode {
	case "volume":
		if n < 0 {
			n = 0
		}
		if n > 100 {
			n = 100
		}
		switch {
		case n < 10:
			return [4]byte{0, 0, 0, digits[n]}
		case n < 100:
			return [4]byte{0, 0, digits[n/10], digits[n%10]}
		default:
			return [4]byte{0, digits[1], digits[0], digits[0]}
		}
	case "timer":
		n -= elapsed
		if n < 0 {
			n = 0
		}
		return [4]byte{digits[n/600], digits[n/60%10], digits[n%60/10], digits[n%10]}
	case "ALARM":
		if frame%12 < 8 {
			return [4]byte{0x77, 0x38, 0x77, 0x50}
		}
		return [4]byte{0, 0x38, 0x77, 0}
	case "ERROR":
		return [4]byte{0x79, 0x50, 0x50, 0}
	case "clock":
		return [4]byte{digits[n/1000], digits[n/100%10], digits[n/10%10], digits[n%10]}
	default:
		return [4]byte{0x3f, 0x71, 0x71, 0}
	}
}
func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: yagpt-indicator selftest|preview")
		os.Exit(2)
	}
	if os.Args[1] == "version" {
		fmt.Println("0.3.2")
		return
	}
	if os.Args[1] == "leds" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer cancel()
		if len(os.Args) >= 4 && os.Args[2] == "profile" && os.Args[3] == "apply" {
			if e := lightingApplyCLI(ctx, os.Args[4:]); e != nil {
				fmt.Fprintln(os.Stderr, e)
				os.Exit(1)
			}
			return
		}
		if e := standaloneLED(ctx, os.Args[2:]); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		return
	}
	if os.Args[1] == "selftest" {
		for f := 0; f < 16; f++ {
			for p := 0; p < 4; p++ {
				if frameValue('G', p, f, 100) != 100 || frameValue('B', p, f, 100) != 0 {
					os.Exit(1)
				}
			}
		}
		fmt.Println("INDICATOR_PATTERN_PASS")
		return
	}
	if os.Args[1] != "preview" && os.Args[1] != "phase" && os.Args[1] != "volume" && os.Args[1] != "timer" && os.Args[1] != "clock" {
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	phasePath, expected := "", ""
	limit := 4 * time.Second
	number := 0
	if os.Args[1] == "volume" || os.Args[1] == "timer" {
		if len(os.Args) != 3 {
			os.Exit(2)
		}
		expected = os.Args[1]
		var err error
		number, err = strconv.Atoi(os.Args[2])
		if err != nil || number < 0 || number > 5999 || expected == "volume" && number > 100 {
			os.Exit(2)
		}
	}
	if os.Args[1] == "clock" {
		if len(os.Args) != 3 || len(os.Args[2]) != 4 {
			os.Exit(2)
		}
		expected = "clock"
		var err error
		number, err = strconv.Atoi(os.Args[2])
		if err != nil || number < 0 || number > 2359 || number%100 > 59 {
			os.Exit(2)
		}
	}
	var notify []io.Writer
	if os.Args[1] == "phase" {
		if len(os.Args) == 5 && os.Args[4] == "--ready" && os.Args[3] == "LISTENING" && os.Geteuid() == 0 {
			notify = []io.Writer{os.Stdout}
			os.Args = os.Args[:4]
		}
		if len(os.Args) != 4 || !validPath(os.Args[2]) {
			os.Exit(2)
		}
		phasePath, expected = os.Args[2], os.Args[3]
		if expected != "LISTENING" && expected != "THINKING" && expected != "SPEAKING" && expected != "ALARM" && expected != "OFFLINE" && expected != "ERROR" {
			os.Exit(2)
		}
		limit = 150 * time.Second
	}
	ctx, t := context.WithTimeout(ctx, limit)
	defer t()
	unlock, e := ledLock("clock")
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	defer unlock()
	var phaseStop context.CancelFunc
	var phaseDone chan struct{}
	if phasePath != "" {
		var phaseCtx context.Context
		phaseCtx, phaseStop = context.WithCancel(ctx)
		phaseDone = make(chan struct{})
		go func() { defer close(phaseDone); runPhaseRing(phaseCtx, phasePath, expected) }()
	}
	e = preview(ctx, liveRoot, liveMute, phasePath, expected, number, notify...)
	if phaseStop != nil {
		phaseStop()
		<-phaseDone
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}

	if len(notify) == 0 {
		fmt.Println("INDICATOR_PREVIEW_PASS")
	}
}
