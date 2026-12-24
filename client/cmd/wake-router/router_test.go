package main

import (
	"encoding/binary"
	"testing"
	"time"
)

func input(seq uint32, level int16) rawFrame {
	f := rawFrame{stream: 9, seq: seq}
	for i := range f.samples {
		if i%2 == 0 {
			f.samples[i] = level
		} else {
			f.samples[i] = level - 1
		}
	}
	return f
}
func TestNoWakeNoAudio(t *testing.T) {
	r := newRouter()
	now := time.Now()
	for j := uint32(1); j < 80; j++ {
		p, w := r.consume(input(j, 1200), now, true)
		if p == nil || w != nil {
			t.Fatal("pre-wake dispatch")
		}
	}
	if r.activate(wakeEvent{r.epoch, 1}, now, true) {
		t.Fatal("stale event")
	}
	if r.activate(wakeEvent{r.epoch + 1, 79}, now, true) {
		t.Fatal("wrong epoch")
	}
}
func TestCaptureAndMute(t *testing.T) {
	r := newRouter()
	now := time.Now()
	for j := uint32(1); j < 100; j++ {
		r.consume(input(j, 5), now, true)
	}
	if !r.activate(wakeEvent{r.epoch, 99}, now, true) {
		t.Fatal("wake rejected")
	}
	for j := uint32(100); j < 160; j++ {
		r.consume(input(j, 1000), now, true)
	}
	_, out := r.consume(input(160, 0), now, false)
	if out != nil || r.mode != "idle" || len(r.samples) != 0 {
		t.Fatal("mute leaked data")
	}
}
func TestAfterWakeOnly(t *testing.T) {
	r := newRouter()
	now := time.Now()
	for j := uint32(1); j <= 30; j++ {
		r.consume(input(j, 5), now, true)
	}
	if !r.activate(wakeEvent{r.epoch, 30}, now, true) {
		t.Fatal("wake")
	}
	var out []byte
	for j := uint32(31); j < 300; j++ {
		v := int16(1200)
		if j >= 81 {
			v = 1
		}
		_, out = r.consume(input(j, v), now, true)
		if len(out) > 0 {
			break
		}
	}
	if len(out) < 44 || string(out[:4]) != "RIFF" || binary.LittleEndian.Uint32(out[24:28]) != 16000 {
		t.Fatal("no reply")
	}
	if len(out) > 44+maxCaptureFrames*320 {
		t.Fatal("capture unbounded")
	}
	if r.mode != "dispatch" {
		t.Fatal(r.mode)
	}
}
func TestGapResets(t *testing.T) {
	r := newRouter()
	n := time.Now()
	r.consume(input(1, 5), n, true)
	e := r.epoch
	r.activate(wakeEvent{e, 1}, n, true)
	r.consume(input(3, 10), n, true)
	if r.epoch == e || r.mode != "idle" || len(r.samples) != 0 {
		t.Fatal("gap not reset")
	}
}
func TestPacket(t *testing.T) {
	b := make([]byte, packetSize)
	copy(b, "RWK1")
	binary.LittleEndian.PutUint32(b[12:16], 48000)
	if _, ok := decodePacket(b); !ok {
		t.Fatal("packet")
	}
	if _, ok := decodePacket(b[:10]); ok {
		t.Fatal("invalid packet")
	}
}
