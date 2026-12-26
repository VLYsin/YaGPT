package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// The microphone is a live pipe, not a file. A server check can take longer
// than the pipe's capacity. The producer must still drain the entire question.
func TestWakeQuestionWhileNamePending(t *testing.T) {
	for _, late := range []bool{false, true} {
		name := "immediate"
		if late {
			name = "pastDeadline"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				mic, writer := io.Pipe()
				defer mic.Close()
				delivered := make(chan struct{})
				started := make(chan struct{})
				go func() {
					defer writer.Close()
					_, _ = io.Copy(writer, wakePDMFixture(40, -30))
					<-started
					if late {
						time.Sleep(6100 * time.Millisecond)
					}
					if _, err := io.Copy(writer, wakePDMFixture(24, -45)); err == nil {
						close(delivered)
					}
				}()
				overrun := false
				c := client{base: "https://fixture.invalid", http: &http.Client{Transport: streamTestRT(func(r *http.Request) (*http.Response, error) {
					close(started)
					select {
					case <-delivered:
					case <-time.After(7 * time.Second):
						overrun = true
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"kind":"gemini","has_question":false}`))}, nil
				})}}
				src := wakeInput{allowed: func() bool { return true }, stopCapture: func() { _ = writer.Close() }}
				req, err := c.readWake(t.Context(), mic, src)
				if overrun {
					t.Error("capture blocked while checking name")
				}
				if err != nil {
					t.Fatal(err)
				}
				if late {
					if req.kind != "" || len(req.wav) > 0 {
						t.Error("accepted a question recorded after the wake deadline")
					}
				} else if !req.follow || req.kind != "gemini" || len(req.wav) != 44+2*wakeBlockOut*(24+45) {
					t.Fatalf("question missing or clipped: %s bytes=%d", req.kind, len(req.wav))
				}
			})
		})
	}
}

func TestWakePendingCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		mic, writer := io.Pipe()
		defer writer.Close()
		defer mic.Close()
		go func() { _, _ = io.Copy(writer, wakePDMFixture(40, -30)) }()
		c := client{base: "https://fixture.invalid", http: &http.Client{Transport: streamTestRT(func(r *http.Request) (*http.Response, error) {
			cancel()
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"kind":"gemini","has_question":true}`))}, nil
		})}}
		src := wakeInput{allowed: func() bool { return true }, stopCapture: func() { _ = writer.Close() }}
		req, err := c.readWake(ctx, mic, src)
		if err != nil || req.kind != "" || len(req.wav) > 0 {
			t.Fatal("cancelled capture was forwarded")
		}
	})
}
