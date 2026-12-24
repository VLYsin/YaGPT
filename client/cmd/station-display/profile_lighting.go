package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"
)

// A server PUT is only a staged profile. Hardware writes require explicit
// standalone mode and independent ownership checks in this local executable.
func standaloneLightingGate(ctx context.Context) func() bool {
	var last time.Time
	var free bool
	return func() bool {
		if ctx.Err() != nil || os.Geteuid() != 0 {
			return false
		}
		if last.IsZero() || time.Since(last) >= 75*time.Millisecond {
			free = nativeLEDsFree()
			last = time.Now()
		}
		return free
	}
}

// Apply the idle clock and keep the ring off. Both leases are acquired before
// any write; an active phase indicator owns the clock lock, so the poll returns
// without changing either group. Roll back only our own values on failure.
func applyIdleLighting(root, text string, brightness int, extras []string, gate, nativeFree func() bool, lock func(string) (func(), error)) error {
	return applyIdleLightingRing(root, text, brightness, extras, nil, gate, nativeFree, lock)
}

func applyIdleLightingRing(root, text string, brightness int, extras []string, ringValues []int, gate, nativeFree func() bool, lock func(string) (func(), error)) error {
	if brightness < 0 || brightness > 100 || !gate() {
		return errors.New("standalone lighting unavailable")
	}
	unlockClock, e := lock("clock")
	if e != nil {
		return e
	}
	defer unlockClock()
	clock, e := acquireLEDs(root, "clock")
	if e != nil {
		return e
	}
	skipRing := ringValues != nil && len(ringValues) == 0
	var ring *ledLease
	if !skipRing {
		unlockRing, e := lock("ring")
		if e != nil {
			return e
		}
		defer unlockRing()
		ring, e = acquireLEDs(root, "ring")
		if e != nil {
			return e
		}
	}
	cv, e := clockFrame(text, extras, brightness, clock.before)
	if e != nil {
		return e
	}
	var rv []int
	if ring != nil {
		rv = make([]int, len(ring.before))
	}
	if ring != nil && ringValues != nil {
		if len(ringValues) != len(rv) {
			return errors.New("wrong ring frame size")
		}
		copy(rv, ringValues)
	}
	ok := false
	defer func() {
		if !ok {
			clock.restore(nativeFree)
			if ring != nil {
				ring.restore(nativeFree)
			}
		}
	}()
	if e = clock.frame(cv, gate); e != nil {
		return e
	}
	if ring != nil {
		if e = ring.frame(rv, gate); e != nil {
			return e
		}
	}
	if !gate() || !nativeFree() {
		return errors.New("standalone lighting ownership lost")
	}
	for i := range clock.before {
		if !clock.owns(i) {
			return errors.New("clock frame verification failed")
		}
	}
	if ring != nil {
		for i := range ring.before {
			if !ring.owns(i) {
				return errors.New("ring frame verification failed")
			}
		}
	}
	ok = true
	return nil
}

func lightingApplyCLI(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("leds profile apply", flag.ContinueOnError)
	text := f.String("clock", "", "four clock digits")
	brightness := f.Int("clock-brightness", -1, "0-100 percent")
	alarm := f.Bool("alarm", false, "show alarm indicator")
	noSeparator := f.Bool("no-separator", false, "hide colon dots")
	noRing := f.Bool("no-ring", false, "do not touch ring LEDs")
	if f.Parse(args) != nil || f.NArg() != 0 || len(*text) != 4 || *brightness < 0 || *brightness > 100 {
		return errors.New("leds profile apply --clock HHMM --clock-brightness 0..100")
	}
	extras := []string{}
	if !*noSeparator {
		extras = []string{"plus1", "plus2"}
	}
	if *alarm {
		extras = append(extras, "degree")
	}
	var ringValues []int
	if *noRing {
		ringValues = []int{}
	}
	if e := applyIdleLightingRing(liveRoot, *text, *brightness, extras, ringValues, standaloneLightingGate(ctx), nativeLEDsFree, ledLock); e != nil {
		return e
	}
	fmt.Println("LIGHTING_APPLIED")
	return nil
}

// The standalone phase indicator uses the authenticated profile already staged by
// the server client. Fixed location and strict owner/mode, bounded JSON, no remote
// paths or credentials. If the file is absent/invalid, retain the previous clock
// indicator and leave ring untouched.
const stagedLightingPath = "/data/opt/etc/yagpt-client/state/lighting-staged.json"

type phaseLightingProfile struct {
	Profile struct {
		Effect               string   `json:"effect"`
		Colors               []string `json:"colors"`
		Brightness           int      `json:"brightness"`
		ClockBrightness      int      `json:"clock_brightness"`
		When                 string   `json:"when"`
		NightEnabled         bool     `json:"night_enabled"`
		NightStart           string   `json:"night_start"`
		NightEnd             string   `json:"night_end"`
		NightClockBrightness int      `json:"night_clock_brightness"`
	} `json:"profile"`
	StagedOnly      bool `json:"staged_only"`
	Applied         bool `json:"applied"`
	StationSwitched bool `json:"station_switched"`
}

func readPhaseLighting(path string) (phaseLightingProfile, error) {
	var p phaseLightingProfile
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return p, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 4096 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return p, errors.New("unsafe lighting profile")
	}
	d := json.NewDecoder(io.LimitReader(f, 4097))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF || !p.StagedOnly || p.Applied || p.StationSwitched {
		return p, errors.New("invalid lighting profile")
	}
	v := p.Profile
	if len(v.Colors) != 6 || v.Brightness < 0 || v.Brightness > 100 || v.ClockBrightness < 0 || v.ClockBrightness > 100 {
		return p, errors.New("invalid lighting profile")
	}
	for _, c := range v.Colors {
		if _, e := parseRGB(c); e != nil || len(c) != 6 {
			return p, errors.New("invalid RGB profile")
		}
	}
	switch v.Effect {
	case "off", "solid", "pulse", "rainbow", "chase":
	default:
		return p, errors.New("invalid ring effect")
	}
	switch v.When {
	case "speaking", "conversation", "manual":
	default:
		return p, errors.New("invalid phase policy")
	}
	return p, nil
}
func phaseRingOn(v phaseLightingProfile, phase string) bool {
	return v.Profile.When == "conversation" && (phase == "LISTENING" || phase == "THINKING" || phase == "SPEAKING") || v.Profile.When == "speaking" && phase == "SPEAKING"
}
func runPhaseRing(ctx context.Context, path, phase string) {
	if !nativeLEDsFree() || !micEnabled(liveMute) {
		return
	}
	gate := standaloneLightingGate(ctx)
	unlock, e := ledLock("ring")
	if e != nil {
		return
	}
	defer unlock()
	// The caller already owns the clock lease for the phase. Idle apply will yield.
	l, e := acquireLEDs(liveRoot, "ring")
	if e != nil {
		return
	}
	defer l.restore(nativeLEDsFree)
	start := time.Now()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	// Reload every 1s, enabling brightness changes during a conversation as the
	// authenticated profile poll updates the local cache.
	var v phaseLightingProfile
	var colors [6]rgb
	var last time.Time
	for {
		if !gate() || !phaseMatches(path, phase) {
			return
		}
		if last.IsZero() || time.Since(last) >= time.Second {
			v, e = readPhaseLighting(stagedLightingPath)
			if e != nil {
				return
			}
			for i, x := range v.Profile.Colors {
				colors[i], _ = parseRGB(x)
			}
			last = time.Now()
		}
		effect := "off"
		if phaseRingOn(v, phase) {
			effect = v.Profile.Effect
		}
		if e = l.frame(ringFrame(effect, colors, v.Profile.Brightness, time.Since(start), l.before), gate); e != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
