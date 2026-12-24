package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fixture(t *testing.T) (string, string, string) {
	t.Helper()
	r := t.TempDir()
	if e := os.Chmod(r, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(r, "direction"), []byte("in"), 0600); e != nil {
		t.Fatal(e)
	}
	m := filepath.Join(r, "mute")
	p := filepath.Join(r, "phase")
	for s := 'A'; s <= 'G'; s++ {
		for i := 1; i <= 4; i++ {
			d := filepath.Join(r, fmt.Sprintf("mini2:white:clock%c%d", s, i))
			if err := os.Mkdir(d, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(d, "brightness"), []byte("90\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.WriteFile(m, []byte("1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("THINKING"), 0600); err != nil {
		t.Fatal(err)
	}
	return r, m, p
}
func TestRestore(t *testing.T) {
	for _, action := range []string{"cancel", "takeover", "muted", "phase"} {
		t.Run(action, func(t *testing.T) {
			r, m, p := fixture(t)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- preview(ctx, r, m, p, "THINKING", 0) }()
			path := filepath.Join(r, "mini2:white:clockG4", "brightness")
			for {
				v, e := get(path)
				if e == nil && v == 0 {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("no frame")
				case <-time.After(time.Millisecond):
				}
			}
			switch action {
			case "takeover":
				if e := set(path, 37); e != nil {
					t.Fatal(e)
				}
			case "muted":
				if e := set(m, 0); e != nil {
					t.Fatal(e)
				}
			case "phase":
				if e := os.WriteFile(p, []byte("LISTENING"), 0600); e != nil {
					t.Fatal(e)
				}
			default:
				cancel()
			}
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("did not yield")
			}
			paths, _ := filepath.Glob(filepath.Join(r, "mini2:*", "brightness"))
			for _, f := range paths {
				v, e := get(f)
				want := 90
				if action == "takeover" && f == path {
					want = 37
				}
				if e != nil || v != want {
					t.Fatalf("%s=%d, want %d", f, v, want)
				}
			}
		})
	}
}
func TestFailClosed(t *testing.T) {
	r, m, p := fixture(t)
	os.Remove(m)
	if preview(context.Background(), r, m, p, "THINKING", 0) == nil {
		t.Fatal("unknown mute")
	}
	os.WriteFile(m, []byte("1\n"), 0600)
	paths, _ := filepath.Glob(filepath.Join(r, "mini2:*", "brightness"))
	for _, f := range paths {
		set(f, 0)
	}
	if preview(context.Background(), r, m, p, "THINKING", 0) == nil {
		t.Fatal("disabled display")
	}
}
func TestNumbers(t *testing.T) {
	if glyphs("timer", 61, 1, 0) != [4]byte{digits[0], digits[1], digits[0], digits[0]} || glyphs("volume", 100, 0, 0) != [4]byte{0, digits[1], digits[0], digits[0]} || glyphs("volume", 30, 0, 0) != [4]byte{0, 0, digits[3], digits[0]} || glyphs("clock", 1510, 0, 0) != [4]byte{digits[1], digits[5], digits[1], digits[0]} {
		t.Fatal("glyph mismatch")
	}
}
func TestResourcePreview(t *testing.T) {
	if os.Getenv("YAGPT_DISPLAY_BENCH") != "1" {
		t.Skip("opt in")
	}
	r, m, _ := fixture(t)
	if err := preview(context.Background(), r, m, "", "LISTENING", 0); err != nil {
		t.Fatal(err)
	}
}
func TestCallerPaths(t *testing.T) {
	for _, p := range []string{"/tmp/yagpt-phase-123/phase", "/tmp/yagpt-wake/phase", "/tmp/yagpt-assistant-abc/phase"} {
		if !validPath(p) {
			t.Fatal(p)
		}
	}
	for _, p := range []string{"/etc/passwd", "/tmp/yagpt-phase-123/../../etc/passwd", "/tmp/yagpt-phase-12/bad/phase"} {
		if validPath(p) {
			t.Fatal(p)
		}
	}
}

type readyWriter chan string

func (w readyWriter) Write(b []byte) (int, error) { w <- string(b); return len(b), nil }
func TestListeningHandshake(t *testing.T) {
	r, m, p := fixture(t)
	if e := os.WriteFile(p, []byte("LISTENING"), 0600); e != nil {
		t.Fatal(e)
	}
	ch := make(readyWriter, 1)
	out := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	go func() { out <- preview(ctx, r, m, p, "LISTENING", 0, ch) }()
	select {
	case msg := <-ch:
		if msg != "READY\n" {
			t.Fatal(msg)
		}
	case <-ctx.Done():
		t.Fatal("no READY")
	}
	for j := 0; j < 28; j++ {
		seg := byte('A' + j/4)
		pos := j % 4
		v, e := get(filepath.Join(r, fmt.Sprintf("mini2:white:clock%c%d", seg, pos+1), "brightness"))
		if e != nil || v != frameValue(seg, pos, 0, 90) {
			t.Fatal("readiness before full frame")
		}
	}
	path := filepath.Join(r, "mini2:white:clockA1", "brightness")
	if e := set(path, 37); e != nil {
		t.Fatal(e)
	}
	if e := <-out; e == nil {
		t.Fatal("ownership loss not reported")
	}
	if v, _ := get(path); v != 37 {
		t.Fatal("overwrote owner")
	}
}
func TestPrivatePhaseAndGate(t *testing.T) {
	r, m, p := fixture(t)
	if !phaseMatches(p, "THINKING") {
		t.Fatal("private phase rejected")
	}
	link := filepath.Join(r, "link")
	os.Symlink(p, link)
	if phaseMatches(link, "THINKING") {
		t.Fatal("accepted symlink")
	}
	os.Chmod(r, 0755)
	if phaseMatches(p, "THINKING") {
		t.Fatal("accepted public phase dir")
	}
	os.Chmod(r, 0700)
	os.WriteFile(filepath.Join(r, "direction"), []byte("out"), 0600)
	if micEnabled(m) {
		t.Fatal("accepted output GPIO")
	}
}
