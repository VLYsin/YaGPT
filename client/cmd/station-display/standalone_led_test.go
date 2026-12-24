package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func ledFixture(t *testing.T, group string) string {
	t.Helper()
	r := t.TempDir()
	for _, n := range ledNames(group) {
		d := filepath.Join(r, n)
		if e := os.Mkdir(d, 0700); e != nil {
			t.Fatal(e)
		}
		max := 255
		if group == "clock" {
			max = 170
		}
		for k, v := range map[string]string{"brightness": "7", "max_brightness": fmt.Sprint(max), "trigger": "[none] timer heartbeat"} {
			if e := os.WriteFile(filepath.Join(d, k), []byte(v), 0600); e != nil {
				t.Fatal(e)
			}
		}
	}
	return r
}
func TestStandaloneLEDLease(t *testing.T) {
	r := ledFixture(t, "ring")
	l, e := acquireLEDs(r, "ring")
	if e != nil {
		t.Fatal(e)
	}
	colors, e := parseColors("FF0000,00FF00,0000FF,FFFFFF,000000,808080")
	if e != nil {
		t.Fatal(e)
	}
	good := func() bool { return true }
	frame := ringFrame("solid", colors, 100, 0, l.before)
	if frame[0] != 255 || frame[4] != 255 || frame[8] != 255 || frame[12] != 0 || frame[15] != 128 {
		t.Fatal(frame)
	}
	if e = l.frame(frame, good); e != nil {
		t.Fatal(e)
	}
	changed := filepath.Join(r, l.before[0].Name, "brightness")
	if e = set(changed, 23); e != nil {
		t.Fatal(e)
	}
	if e = l.frame(frame, good); e == nil {
		t.Fatal("did not yield to another owner")
	}
	l.restore(good)
	for i, s := range l.before {
		v, e := get(filepath.Join(r, s.Name, "brightness"))
		want := 7
		if i == 0 {
			want = 23
		}
		if e != nil || v != want {
			t.Fatal(s.Name, v, want, e)
		}
	}
	if e = os.WriteFile(filepath.Join(r, l.before[1].Name, "trigger"), []byte("none [timer]"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = acquireLEDs(r, "ring"); e == nil {
		t.Fatal("active trigger acquired")
	}
}
func TestStandaloneLEDEffects(t *testing.T) {
	r := ledFixture(t, "ring")
	l, _ := acquireLEDs(r, "ring")
	c, _ := parseColors("FFFFFF")
	for _, effect := range []string{"off", "pulse", "rainbow", "chase", "solid"} {
		for _, ms := range []int{0, 100, 999, 6000} {
			v := ringFrame(effect, c, 63, time.Duration(ms)*time.Millisecond, l.before)
			for _, n := range v {
				if n < 0 || n > 161 {
					t.Fatal(effect, n)
				}
				if effect == "off" && n != 0 {
					t.Fatal("off")
				}
			}
		}
	}
	if _, e := parseColors("red"); e == nil {
		t.Fatal("invalid color")
	}
	if e := l.frame(ringFrame("solid", c, 100, 0, l.before), func() bool { return false }); e == nil {
		t.Fatal("unavailable gate")
	}
}
func TestStandaloneClock(t *testing.T) {
	r := ledFixture(t, "clock")
	l, e := acquireLEDs(r, "clock")
	if e != nil {
		t.Fatal(e)
	}
	v, e := clockFrame("12-H", []string{"degree", "plus4"}, 50, l.before)
	if e != nil || len(v) != 34 || v[0] != 0 || v[1] != 85 || v[28] != 85 || v[33] != 85 {
		t.Fatal(v, e)
	}
	if _, e = clockFrame("test", nil, 50, l.before); e == nil {
		t.Fatal("unknown glyph")
	}
}

func TestStandaloneIdleLightingApplyAndLock(t *testing.T) {
	root := ledFixture(t, "clock")
	ring := ledFixture(t, "ring")
	for _, n := range ledNames("ring") {
		if e := os.Rename(filepath.Join(ring, n), filepath.Join(root, n)); e != nil {
			t.Fatal(e)
		}
	}
	good := func() bool { return true }
	deny := func() bool { return false }
	freeLock := func(string) (func(), error) { return func() {}, nil }
	heldClock := func(group string) (func(), error) {
		if group == "clock" {
			return nil, fmt.Errorf("phase owns clock")
		}
		t.Fatal("ring lock attempted after clock contention")
		return nil, nil
	}
	if e := applyIdleLighting(root, "1234", 25, []string{"plus1", "plus2"}, deny, good, freeLock); e == nil {
		t.Fatal("native gate ignored")
	}
	if e := applyIdleLighting(root, "1234", 25, []string{"plus1", "plus2"}, good, good, heldClock); e == nil {
		t.Fatal("stole active phase lock")
	}
	for _, n := range append(ledNames("ring"), ledNames("clock")...) {
		v, _ := get(filepath.Join(root, n, "brightness"))
		if v != 7 {
			t.Fatalf("blocked apply changed %s", n)
		}
	}
	if e := applyIdleLighting(root, "1234", 25, []string{"plus1", "plus2"}, good, good, freeLock); e != nil {
		t.Fatal(e)
	}
	states, e := readLEDs(root, "clock")
	if e != nil {
		t.Fatal(e)
	}
	want, _ := clockFrame("1234", []string{"plus1", "plus2"}, 25, states)
	for i, v := range states {
		if v.Value != want[i] {
			t.Fatal(i, v.Value, want[i])
		}
	}
	if e := applyIdleLighting(root, "1234", 0, []string{"plus1", "plus2"}, good, good, freeLock); e != nil {
		t.Fatal(e)
	}
	for _, n := range append(ledNames("ring"), ledNames("clock")...) {
		v, _ := get(filepath.Join(root, n, "brightness"))
		if v != 0 {
			t.Fatal("zero brightness not applied", n, v)
		}
	}
}

func TestPhaseLightingProfileTiming(t *testing.T) {
	var p phaseLightingProfile
	p.Profile.When = "conversation"
	if !phaseRingOn(p, "LISTENING") || !phaseRingOn(p, "THINKING") || !phaseRingOn(p, "SPEAKING") || phaseRingOn(p, "ALARM") {
		t.Fatal("conversation")
	}
	p.Profile.When = "speaking"
	if phaseRingOn(p, "LISTENING") || !phaseRingOn(p, "SPEAKING") {
		t.Fatal("speaking")
	}
	p.Profile.When = "manual"
	if phaseRingOn(p, "SPEAKING") {
		t.Fatal("manual must not light automatically")
	}
}
