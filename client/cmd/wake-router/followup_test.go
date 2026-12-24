package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func followTestConfig() followupConfig {
	return followupConfig{true, 2, 5 * time.Second, 2 * time.Second}
}
func followGrant() *followupGrant { return newFollowupGrant("dialog", time.Now().Add(time.Second)) }
func followHooks() followupHooks {
	return followupHooks{func() bool { return true }, func() bool { return true },
		func(context.Context) (func(), error) { return func() {}, nil },
		func(context.Context) ([]byte, error) { return wav([]int16{200, 150, 100}), nil },
		func(context.Context, []byte) error { return nil },
	}
}
func TestFollowupTwoTurnsVisibleAndScrubbed(t *testing.T) {
	var c followupController
	h := followHooks()
	var visible bool
	var delivered [][]byte
	h.indicator = func(context.Context) (func(), error) {
		if visible {
			t.Fatal("overlap")
		}
		visible = true
		return func() { visible = false }, nil
	}
	h.capture = func(context.Context) ([]byte, error) {
		if !visible {
			t.Fatal("hidden capture")
		}
		return wav([]int16{999, 888}), nil
	}
	h.answer = func(ctx context.Context, b []byte) error {
		if visible || !followupWAV(b, time.Second) {
			t.Fatal("overlap or invalid")
		}
		delivered = append(delivered, b)
		return nil
	}
	g := followGrant()
	if out := c.run(context.Background(), g, followTestConfig(), h); out != (followupResult{2, "turn_limit"}) {
		t.Fatal(out)
	}
	if c.run(context.Background(), g, followTestConfig(), h).Reason != "not_authorized" {
		t.Fatal("grant reused")
	}
	for _, b := range delivered {
		for _, v := range b {
			if v != 0 {
				t.Fatal("audio retained")
			}
		}
	}
}
func TestFollowupDeniedNoCapture(t *testing.T) {
	h := followHooks()
	h.capture = func(context.Context) ([]byte, error) { t.Fatal("unexpected capture"); return nil, nil }
	c := &followupController{}
	cfg := followTestConfig()
	for _, g := range []*followupGrant{nil, newFollowupGrant("listen", time.Now().Add(time.Second)), newFollowupGrant("dialog", time.Now().Add(-time.Second)), newFollowupGrant("dialog", time.Now().Add(10*time.Second))} {
		if out := c.run(context.Background(), g, cfg, h); out.Reason != "not_authorized" {
			t.Fatal(out)
		}
	}
	for _, cfg := range []followupConfig{{}, {true, 4, 30 * time.Second, time.Second * 3}, {true, 3, 61 * time.Second, 3 * time.Second}, {true, 3, 30 * time.Second, 7 * time.Second}} {
		if out := c.run(context.Background(), followGrant(), cfg, h); out.Reason != "unavailable" {
			t.Fatal(out)
		}
	}
	h.mic = func() bool { return false }
	if out := c.run(context.Background(), followGrant(), cfg, h); out.Reason != "gate_closed" {
		t.Fatal(out)
	}
	h.mic = func() bool { return true }
	h.ready = func() bool { return false }
	if out := c.run(context.Background(), followGrant(), cfg, h); out.Reason != "gate_closed" {
		t.Fatal(out)
	}
	h.ready = func() bool { return true }
	h.indicator = func(context.Context) (func(), error) { return nil, errors.New("display busy") }
	if out := c.run(context.Background(), followGrant(), cfg, h); out.Reason != "capture_failed" {
		t.Fatal(out)
	}
}
func TestFollowupCancellationAndMute(t *testing.T) {
	for _, stage := range []string{"capture", "answer"} {
		for _, reason := range []string{"cancelled", "gate_closed"} {
			t.Run(stage+"/"+reason, func(t *testing.T) {
				var mic atomic.Bool
				mic.Store(true)
				h := followHooks()
				h.mic = mic.Load
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				started := make(chan struct{})
				done := make(chan followupResult, 1)
				var cleanup atomic.Bool
				h.indicator = func(context.Context) (func(), error) { return func() { cleanup.Store(true) }, nil }
				wait := func(ctx context.Context) error { close(started); <-ctx.Done(); return ctx.Err() }
				if stage == "capture" {
					h.capture = func(ctx context.Context) ([]byte, error) { return nil, wait(ctx) }
				} else {
					h.answer = func(ctx context.Context, b []byte) error { return wait(ctx) }
				}
				c := &followupController{}
				go func() { done <- c.run(ctx, followGrant(), followTestConfig(), h) }()
				select {
				case <-started:
				case <-time.After(time.Second):
					t.Fatal("not started")
				}
				if x := c.run(ctx, followGrant(), followTestConfig(), h); x.Reason != "busy" {
					t.Fatal(x)
				}
				if reason == "cancelled" {
					cancel()
				} else {
					mic.Store(false)
				}
				select {
				case got := <-done:
					if got.Reason != reason || !cleanup.Load() {
						t.Fatal(got, cleanup.Load())
					}
				case <-time.After(time.Second):
					t.Fatal("cancel failed")
				}
			})
		}
	}
}
func TestFollowupDoesNotReplayOrResume(t *testing.T) {
	c := &followupController{}
	for _, test := range []string{"silence", "invalid_audio", "reply_failed", "gate_closed", "timeout"} {
		t.Run(test, func(t *testing.T) {
			h := followHooks()
			var calls atomic.Int32
			var ready atomic.Bool
			ready.Store(true)
			h.ready = ready.Load
			ctx := context.Background()
			cancel := func() {}
			defer func() { cancel() }()
			h.answer = func(context.Context, []byte) error { calls.Add(1); return nil }
			switch test {
			case "silence":
				h.capture = func(context.Context) ([]byte, error) { return nil, nil }
			case "invalid_audio":
				h.capture = func(context.Context) ([]byte, error) { return []byte("not WAV"), nil }
			case "reply_failed":
				h.answer = func(context.Context, []byte) error {
					calls.Add(1)
					return errors.New("already dispatched; failure is not safe to retry")
				}
			case "gate_closed":
				h.answer = func(context.Context, []byte) error { calls.Add(1); ready.Store(false); return nil }
			case "timeout":
				var timeoutCancel context.CancelFunc
				ctx, timeoutCancel = context.WithTimeout(ctx, 60*time.Millisecond)
				defer timeoutCancel()
				h.capture = func(c context.Context) ([]byte, error) { <-c.Done(); return nil, c.Err() }
			}
			if x := c.run(ctx, followGrant(), followTestConfig(), h); x.Reason != test {
				t.Fatal(x)
			}
			if calls.Load() > 1 {
				t.Fatal("reply replayed")
			}
		})
	}
}
