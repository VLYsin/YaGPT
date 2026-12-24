package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestFeedbackRoute(t *testing.T) {
	for _, tc := range []struct {
		e error
		k feedbackKind
	}{{errVoiceTransport, fbOffline}, {apiFailure{409, "auth_required"}, fbAuth}, {apiFailure{429, "rate_limited"}, fbBusy}, {apiFailure{422, "no_speech"}, fbNoSpeech}, {context.Canceled, fbNone}, {apiFailure{408, "turn_cancelled"}, fbNone}, {errors.New("secret"), fbNone}} {
		if got := feedbackFor(tc.e); got != tc.k {
			t.Fatalf("classification %d != %d", got, tc.k)
		}
	}
}
func TestFeedbackAssets(t *testing.T) {
	dir := t.TempDir()
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	f := filepath.Join(dir, fbNames[fbAuth])
	b := feedbackChime(fbAuth)
	if e := os.WriteFile(f, b, 0600); e != nil {
		t.Fatal(e)
	}
	if len(trustedFeedback(dir, fbAuth)) != len(b) {
		t.Fatal("valid asset rejected")
	}
	if e := os.Chmod(f, 0666); e != nil {
		t.Fatal(e)
	}
	if trustedFeedback(dir, fbAuth) != nil {
		t.Fatal("public asset")
	}
	if e := os.Symlink(f, filepath.Join(dir, fbNames[fbBusy])); e != nil {
		t.Fatal(e)
	}
	if trustedFeedback(dir, fbBusy) != nil {
		t.Fatal("followed symlink")
	}
	if e := syscall.Mkfifo(filepath.Join(dir, fbNames[fbOffline]), 0600); e != nil {
		t.Fatal(e)
	}
	if trustedFeedback(dir, fbOffline) != nil {
		t.Fatal("opened fifo")
	}
	b[40]++
	if feedbackWAV(b) {
		t.Fatal("bad size")
	}
	for k := fbOffline; k <= fbNoSpeech; k++ {
		if !feedbackWAV(feedbackChime(k)) {
			t.Fatal(k)
		}
	}
}
func TestFeedbackPlaybackGuards(t *testing.T) {
	for _, scenario := range []string{"allowed", "cancel", "mute", "busy", "not-explicit", "mute-during-load", "cancel-during-load"} {
		ctx, cancel := context.WithCancel(context.Background())
		allow := scenario != "mute" && scenario != "busy"
		if scenario == "cancel" {
			cancel()
		}
		loaded, played := false, false
		emitVoiceFeedback(ctx, errVoiceTransport, scenario != "not-explicit", func() bool { return allow }, func(feedbackKind) []byte {
			loaded = true
			if scenario == "mute-during-load" {
				allow = false
			}
			if scenario == "cancel-during-load" {
				cancel()
			}
			return nil
		}, func(_ context.Context, b []byte) error {
			played = true
			if !feedbackWAV(b) {
				t.Fatal("invalid fallback")
			}
			return nil
		})
		cancel()
		if played != (scenario == "allowed") {
			t.Fatal(scenario)
		}
		if loaded && (scenario == "mute" || scenario == "busy" || scenario == "cancel" || scenario == "not-explicit") {
			t.Fatalf("%s read assets", scenario)
		}
	}
}
