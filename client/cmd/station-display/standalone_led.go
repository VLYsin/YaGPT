package main

// Explicit standalone LED controller for the verified Mini 2. Status is
// read-only; previews cannot claim stock Alice's LEDs while Quasar is running.
import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type rgb [3]uint8
type ledState struct {
	Name    string `json:"name"`
	Value   int    `json:"brightness"`
	Max     int    `json:"max_brightness"`
	Trigger string `json:"trigger"`
}
type ledLease struct {
	root   string
	before []ledState
	last   []int
}

func ledNames(group string) []string {
	var names []string
	if group == "ring" {
		for i := 1; i <= 6; i++ {
			for _, c := range []string{"red", "green", "blue"} {
				names = append(names, fmt.Sprintf("mini2:%s:ring%d", c, i))
			}
		}
	} else if group == "clock" {
		for i := 1; i <= 4; i++ {
			for c := 'A'; c <= 'G'; c++ {
				names = append(names, fmt.Sprintf("mini2:white:clock%c%d", c, i))
			}
		}
		names = append(names, "mini2:white:clockDEGREE", "mini2:white:clockMINUS", "mini2:white:clockPLUS1", "mini2:white:clockPLUS2", "mini2:white:clockPLUS3", "mini2:white:clockPLUS4")
	}
	return names
}

func currentTrigger(dir string) (string, error) {
	b, e := os.ReadFile(filepath.Join(dir, "trigger"))
	if e != nil || len(b) > 4096 {
		return "", errors.New("LED trigger unavailable")
	}
	var result string
	for _, s := range strings.Fields(string(b)) {
		if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
			if result != "" || len(s) < 3 {
				return "", errors.New("ambiguous LED trigger")
			}
			result = s[1 : len(s)-1]
		}
	}
	if result == "" {
		return "", errors.New("unknown LED trigger")
	}
	return result, nil
}
func readLEDs(root, group string) ([]ledState, error) {
	names := ledNames(group)
	if len(names) == 0 {
		return nil, errors.New("unsupported LED group")
	}
	out := make([]ledState, 0, len(names))
	for _, name := range names {
		dir := filepath.Join(root, name)
		value, e := get(filepath.Join(dir, "brightness"))
		if e != nil {
			return nil, e
		}
		max, e := get(filepath.Join(dir, "max_brightness"))
		if e != nil || max < 1 || max > 255 || value < 0 || value > max {
			return nil, errors.New("invalid LED limits")
		}
		trig, e := currentTrigger(dir)
		if e != nil {
			return nil, e
		}
		out = append(out, ledState{name, value, max, trig})
	}
	return out, nil
}
func acquireLEDs(root, group string) (*ledLease, error) {
	before, e := readLEDs(root, group)
	if e != nil {
		return nil, e
	}
	l := &ledLease{root: root, before: before, last: make([]int, len(before))}
	for i, s := range before {
		if s.Trigger != "none" {
			return nil, errors.New("active LED trigger; refusing to replace native ownership")
		}
		l.last[i] = s.Value
	}
	return l, nil
}
func (l *ledLease) owns(i int) bool {
	d := filepath.Join(l.root, l.before[i].Name)
	v, e := get(filepath.Join(d, "brightness"))
	if e != nil || v != l.last[i] {
		return false
	}
	tr, e := currentTrigger(d)
	return e == nil && tr == "none"
}
func (l *ledLease) frame(v []int, gate func() bool) error {
	if len(v) != len(l.before) {
		return errors.New("wrong LED frame size")
	}
	if !gate() {
		return errors.New("LED ownership unavailable")
	}
	for i, x := range v {
		if x < 0 || x > l.before[i].Max || !l.owns(i) {
			return errors.New("LED changed externally or value out of range")
		}
	}
	for i, x := range v {
		if x == l.last[i] {
			continue
		}
		if !gate() || !l.owns(i) {
			return errors.New("LED ownership lost")
		}
		if e := set(filepath.Join(l.root, l.before[i].Name, "brightness"), x); e != nil {
			return e
		}
		l.last[i] = x
	}
	return nil
}
func (l *ledLease) restore(nativeFree func() bool) {
	for i, s := range l.before {
		if !nativeFree() {
			return
		} // another subsystem owns the display now
		if l.last[i] != s.Value && l.owns(i) {
			_ = set(filepath.Join(l.root, s.Name, "brightness"), s.Value)
		}
	}
}

func parseRGB(s string) (rgb, error) {
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 {
		return rgb{}, errors.New("color must be RRGGBB")
	}
	n, e := strconv.ParseUint(s, 16, 24)
	if e != nil {
		return rgb{}, errors.New("invalid RGB")
	}
	return rgb{uint8(n >> 16), uint8(n >> 8), uint8(n)}, nil
}
func parseColors(s string) ([6]rgb, error) {
	var colors [6]rgb
	a := strings.Split(s, ",")
	if len(a) != 1 && len(a) != 6 {
		return colors, errors.New("specify one RGB color or six zone colors")
	}
	for i := range colors {
		j := i
		if len(a) == 1 {
			j = 0
		}
		c, e := parseRGB(strings.TrimSpace(a[j]))
		if e != nil {
			return colors, e
		}
		colors[i] = c
	}
	return colors, nil
}
func hsv(h float64) rgb {
	h = h - math.Floor(h)
	x := h * 6
	i := int(x)
	f := x - float64(i)
	p := uint8(math.Round(255 * f))
	q := 255 - p
	switch i {
	case 0:
		return rgb{255, p, 0}
	case 1:
		return rgb{q, 255, 0}
	case 2:
		return rgb{0, 255, p}
	case 3:
		return rgb{0, q, 255}
	case 4:
		return rgb{p, 0, 255}
	default:
		return rgb{255, 0, q}
	}
}
func ringFrame(effect string, colors [6]rgb, percent int, elapsed time.Duration, states []ledState) []int {
	out := make([]int, 18)
	t := elapsed.Seconds()
	for i, c := range colors {
		level := float64(percent) / 100
		switch effect {
		case "off":
			level = 0
		case "pulse":
			level *= 0.15 + 0.85*(1-math.Cos(t*math.Pi))/2
		case "rainbow":
			c = hsv(t/6 + float64(i)/6)
		case "chase":
			if i != int(t*4)%6 {
				level *= 0.12
			}
		}
		for j, x := range c {
			k := i*3 + j
			out[k] = int(math.Round(float64(x) / 255 * float64(states[k].Max) * level))
		}
	}
	return out
}
func clockFrame(text string, extras []string, percent int, states []ledState) ([]int, error) {
	if len(text) != 4 {
		return nil, errors.New("clock text must have four ASCII characters")
	}
	m := map[byte]byte{' ': 0, '-': 0x40, 'A': 0x77, 'b': 0x7c, 'C': 0x39, 'd': 0x5e, 'E': 0x79, 'F': 0x71, 'H': 0x76, 'L': 0x38, 'P': 0x73, 'U': 0x3e,
		'Y': 0x6e, 'y': 0x6e, 'G': 0x3d, 'g': 0x3d, 'T': 0x78, 't': 0x78, 'R': 0x50, 'r': 0x50, 'O': 0x3f, 'o': 0x3f}
	for i, d := range digits {
		m[byte('0'+i)] = d
	}
	out := make([]int, len(states))
	for i, x := range []byte(text) {
		mask, ok := m[x]
		if !ok {
			return nil, errors.New("unsupported clock glyph")
		}
		for j := 0; j < 7; j++ {
			k := i*7 + j
			if mask&(1<<j) != 0 {
				out[k] = states[k].Max * percent / 100
			}
		}
	}
	allowed := map[string]int{"degree": 28, "minus": 29, "plus1": 30, "plus2": 31, "plus3": 32, "plus4": 33}
	for _, e := range extras {
		if e == "" {
			continue
		}
		k, ok := allowed[e]
		if !ok {
			return nil, errors.New("unknown clock auxiliary LED")
		}
		out[k] = states[k].Max * percent / 100
	}
	return out, nil
}
func nativeLEDsFree() bool {
	err := exec.Command("pidof", "quasar_launcher2", "maind").Run()
	var x *exec.ExitError
	return errors.As(err, &x) && x.ExitCode() == 1
}
func ledLock(group string) (func(), error) {
	// Lock a known root-only file; reject symlinks/nonregular files/other owners.
	path := "/tmp/yagpt-display-" + group + ".lock"
	fd, e := syscall.Open(path, syscall.O_RDWR|syscall.O_CREAT|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if e != nil {
		return nil, e
	}
	var st syscall.Stat_t
	if syscall.Fstat(fd, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Mode&0077 != 0 || st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 {
		syscall.Close(fd)
		return nil, errors.New("unsafe display lock")
	}
	if e = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		syscall.Close(fd)
		return nil, errors.New("display already owned")
	}
	return func() { _ = syscall.Flock(fd, syscall.LOCK_UN); _ = syscall.Close(fd) }, nil
}

func standaloneLED(ctx context.Context, args []string) error {
	if len(args) < 2 {
		return errors.New("usage: leds ring|clock status|preview [options]")
	}
	group, verb := args[0], args[1]
	if group != "ring" && group != "clock" {
		return errors.New("unknown LED group")
	}
	if verb == "status" && len(args) == 2 {
		states, e := readLEDs(liveRoot, group)
		if e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"group": group, "native_free": nativeLEDsFree(), "channels": states})
	}
	if verb != "preview" {
		return errors.New("unknown LED operation")
	}
	f := flag.NewFlagSet("leds preview", flag.ContinueOnError)
	brightness := f.Int("brightness", 50, "0-100 percent")
	duration := f.Duration("duration", 3*time.Second, "100ms to 15s")
	effect := f.String("effect", "solid", "solid, off, pulse, rainbow, chase")
	colors := f.String("colors", "2080FF", "one or six RRGGBB colors")
	text := f.String("text", "1234", "four clock glyphs")
	aux := f.String("aux", "", "comma separated degree,minus,plus1,plus2,plus3,plus4")
	if e := f.Parse(args[2:]); e != nil {
		return e
	}
	if f.NArg() != 0 || *brightness < 0 || *brightness > 100 || *duration < 100*time.Millisecond || *duration > 15*time.Second {
		return errors.New("invalid LED preview limits")
	}
	switch *effect {
	case "solid", "off", "pulse", "rainbow", "chase":
	default:
		return errors.New("unknown effect")
	}
	if group == "clock" && *effect != "solid" {
		return errors.New("clock preview uses solid glyphs")
	}
	c, e := parseColors(*colors)
	if e != nil {
		return e
	}
	// Never run preview concurrently with stock firmware. No trigger changes.
	var lastNativeCheck time.Time
	var nativeFree bool
	gate := func() bool {
		if os.Geteuid() != 0 || !micEnabled(liveMute) {
			return false
		}
		if time.Since(lastNativeCheck) >= 75*time.Millisecond {
			nativeFree = nativeLEDsFree()
			lastNativeCheck = time.Now()
		}
		return nativeFree
	}
	if !gate() {
		return errors.New("preview blocked: native Alice active or hardware mute")
	}
	unlock, e := ledLock(group)
	if e != nil {
		return e
	}
	defer unlock()
	l, e := acquireLEDs(liveRoot, group)
	if e != nil {
		return e
	}
	defer l.restore(nativeLEDsFree)
	var clock []int
	if group == "clock" {
		clock, e = clockFrame(*text, strings.Split(*aux, ","), *brightness, l.before)
		if e != nil {
			return e
		}
	}
	start := time.Now()
	timer := time.NewTimer(*duration)
	defer timer.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		v := clock
		if group == "ring" {
			v = ringFrame(*effect, c, *brightness, time.Since(start), l.before)
		}
		if e := l.frame(v, gate); e != nil {
			return e
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		case <-ticker.C:
		}
	}
}
