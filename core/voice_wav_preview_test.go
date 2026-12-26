package main

import (
	"context"
	"testing"
)

type wavToolProbe struct {
	fakeVoice
	calls   int
	granted bool
}

func (p *wavToolProbe) ExchangeWithTools(_ context.Context, _ []byte, tool voiceToolFunc) ([]byte, error) {
	p.calls++
	p.granted = tool != nil
	return turnWAV(), nil
}

func TestWAVPreviewAuthority(t *testing.T) {
	s := announcementCore(t)
	for _, tc := range []struct {
		query  string
		status int
		tools  bool
	}{
		{"", 200, false},
		{"?execute=false", 200, false},
		{"?execute=true", 200, true},
		{"?execute=maybe", 400, false},
		{"?execute=false&execute=true", 400, false},
		{"?execute=true&execute=false", 400, false},
	} {
		for _, device := range []bool{false, true} {
			p := &wavToolProbe{}
			s.voice = p
			var code int
			if device {
				code = postAudio(t, s, "voice"+tc.query).Code
			} else {
				code = call(s, "POST", "/v1/voice"+tc.query, string(turnWAV()), true).Code
			}
			if code != tc.status || p.granted != tc.tools || (p.calls == 1) != (tc.status == 200) {
				t.Errorf("device=%v query=%s: status=%d tools=%t calls=%d", device, tc.query, code, p.granted, p.calls)
			}
		}
	}
}
