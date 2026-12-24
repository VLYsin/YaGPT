package main

import (
	"context"
	"testing"
)

type fakeHardware struct {
	v   int
	set int
}

func (h *fakeHardware) volume(context.Context) (int, error)      { return h.v, nil }
func (h *fakeHardware) setVolume(_ context.Context, v int) error { h.v = v; h.set++; return nil }
func (h *fakeHardware) muted() bool                              { return false }
func TestDeviceActions(t *testing.T) {
	h := &fakeHardware{v: 95}
	c := context.Background()
	ten := 10
	if _, e := executeLocalAction(c, h, deviceAction{Type: "device", Operation: "volume_up", Value: &ten}); e != nil || h.v != 100 {
		t.Fatal(e, h.v)
	}
	if _, e := executeLocalAction(c, h, deviceAction{Type: "device", Operation: "volume_down", Value: &ten}); e != nil || h.v != 90 {
		t.Fatal(e, h.v)
	}
	bad := 101
	if _, e := executeLocalAction(c, h, deviceAction{Type: "device", Operation: "volume_set", Value: &bad}); e == nil {
		t.Fatal("out of range")
	}
	if _, e := executeLocalAction(c, h, deviceAction{Type: "device", Operation: "bash"}); e == nil {
		t.Fatal("arbitrary command")
	}
	if _, e := executeLocalAction(c, h, deviceAction{Type: "device", Operation: "playback_stop"}); e != nil || h.set != 2 {
		t.Fatal(e, h.set)
	}
	if v, e := parseVolume([]byte("Front Left: Playback 153 [60%] [-20.40dB]")); e != nil || v != 60 {
		t.Fatal(v, e)
	}
}
