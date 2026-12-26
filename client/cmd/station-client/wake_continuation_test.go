package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// The wake recognizer only sees a three-second prefix. A positive match with
// speech still in progress must preserve the rest of that same utterance.
func TestWakeDirectContinuation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		blocks []int
		want   int
	}{
		{"continuous", []int{420, -30}, 450},
		{"preroll", []int{-42, 390, -30}, 450},
		{"pause-at-cut", []int{285, -30, 180, -50}, 315},
		{"pause-before-cut", []int{270, -30, 180, -50}, 300},
		{"pause-within-sentence", []int{285, -25, 60, -30}, 400},
		{"six-second-limit", []int{720, -30}, 600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var checks int
			c := client{base: "https://fixture.invalid", http: &http.Client{Transport: streamTestRT(func(r *http.Request) (*http.Response, error) {
				checks++
				if r.URL.Path != "/wake-check" || r.ContentLength != 44+2*wakeMaxUtt {
					t.Fatal("unexpected second check or unbounded prefix")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"kind":"gpt","has_question":true}`))}, nil
			})}}
			src := wakeInput{allowed: func() bool { return true }, stopCapture: func() {}}
			req, err := c.readWake(t.Context(), wakePDMFixture(tc.blocks...), src)
			if err != nil || checks != 1 || req.kind != "gpt" || req.follow || !validWAV(req.wav, true) || len(req.wav) != 44+2*wakeBlockOut*tc.want {
				t.Fatalf("checks=%d kind=%q follow=%v frames=%d want=%d err=%v", checks, req.kind, req.follow, (len(req.wav)-44)/(2*wakeBlockOut), tc.want, err)
			}
		})
	}
}

func TestWakeDirectContinuationGuard(t *testing.T) {
	for _, test := range []string{"deadline", "mute", "lost-focus", "cancel"} {
		t.Run(test, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				reader, writer := io.Pipe()
				defer reader.Close()
				defer writer.Close()
				var permitted atomic.Bool
				permitted.Store(true)
				started := make(chan struct{})
				added := make(chan struct{})
				go func() {
					_, _ = io.Copy(writer, wakePDMFixture(300))
					<-started
					_, _ = io.Copy(writer, wakePDMFixture(30))
					close(added)
				}()
				c := client{base: "https://fixture.invalid", http: &http.Client{Transport: streamTestRT(func(r *http.Request) (*http.Response, error) {
					close(started)
					<-added
					time.Sleep(2 * time.Second)
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"kind":"gemini","text":"gemini команда"}`))}, nil
				})}}
				src := wakeInput{allowed: func() bool { return test != "lost-focus" || permitted.Load() }, confirm: permitted.Load, stopCapture: func() {
					if test == "cancel" {
						cancel()
					}
					if test == "mute" || test == "lost-focus" {
						permitted.Store(false)
					}
					_ = writer.Close()
				}}
				start := time.Now()
				req, err := c.readWake(ctx, reader, src)
				if err != nil {
					t.Fatal(err)
				}
				if test == "deadline" {
					if req.kind != "gemini" || req.follow || len(req.wav) != 44+2*wakeBlockOut*330 || time.Since(start) != 3*time.Second {
						t.Errorf("wrong tail or deadline: frames=%d elapsed=%v", (len(req.wav)-44)/(2*wakeBlockOut), time.Since(start))
					}
				} else if req.kind != "" || len(req.wav) != 0 {
					t.Error("capture forwarded despite lost permission")
				}
			})
		})
	}
}
