package main

import (
	"encoding/binary"
	"math"
	"time"
)

const packetSize = 16 + 480*2
const frameSamples = 160
const preRollFrames = 30
const maxCaptureFrames = 600 // 6s, 192KiB
type rawFrame struct {
	stream, seq uint32
	samples     [480]int16
}
type frame struct {
	epoch, seq uint32
	pcm        [frameSamples]int16
}
type wakeEvent struct{ epoch, seq uint32 }

func decodePacket(b []byte) (rawFrame, bool) {
	var f rawFrame
	if len(b) != packetSize || string(b[:4]) != "RWK1" || binary.LittleEndian.Uint32(b[12:16]) != 48000 {
		return f, false
	}
	f.stream = binary.LittleEndian.Uint32(b[4:8])
	f.seq = binary.LittleEndian.Uint32(b[8:12])
	for i := range f.samples {
		f.samples[i] = int16(binary.LittleEndian.Uint16(b[16+i*2:]))
	}
	return f, true
}
func rms(f [160]int16) float64 {
	var sum int64
	for _, v := range f {
		z := int64(v)
		sum += z * z
	}
	return math.Sqrt(float64(sum) / 160)
}
func wav(pcm []int16) []byte {
	n := len(pcm) * 2
	b := make([]byte, 44+n)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(n+36))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], 16000)
	binary.LittleEndian.PutUint32(b[28:], 32000)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(n))
	for i, s := range pcm {
		binary.LittleEndian.PutUint16(b[44+i*2:], uint16(s))
	}
	return b
}

type router struct {
	epoch, stream, last     uint32
	have                    bool
	filter                  decimator
	ring                    [preRollFrames]frame
	ringPos, ringCount      int
	noise                   float64
	mode                    string
	cooldown                time.Time
	samples                 []int16
	voiced, silence, frames int
	threshold               float64
	resets, wakes, drops    uint64
}

func newRouter() *router { return &router{epoch: 1, mode: "idle", noise: 40} }
func (r *router) reset(now time.Time) {
	r.epoch++
	if r.epoch == 0 {
		r.epoch = 1
	}
	r.have = false
	r.filter.reset()
	clear(r.ring[:])
	r.ringCount = 0
	r.ringPos = 0
	clear(r.samples)
	r.samples = nil
	r.voiced = 0
	r.silence = 0
	r.frames = 0
	r.noise = 40
	r.mode = "idle"
	r.resets++
	r.cooldown = now
}
func (r *router) complete(now time.Time) { r.reset(now); r.cooldown = now.Add(800 * time.Millisecond) }
func (r *router) consume(f rawFrame, now time.Time, permit bool) (*frame, []byte) {
	if !permit {
		if r.have || r.mode != "idle" {
			r.reset(now)
		}
		return nil, nil
	}
	if r.mode == "dispatch" || now.Before(r.cooldown) {
		return nil, nil
	}
	if r.have && (f.stream != r.stream || f.seq != r.last+1) {
		r.reset(now)
		r.drops++
	}
	r.have = true
	r.stream = f.stream
	r.last = f.seq
	p := frame{r.epoch, f.seq, r.filter.convert(f.samples)}
	if r.mode == "record" {
		return nil, r.capture(p, now)
	}
	amp := rms(p.pcm)
	if amp < r.noise*2.5 {
		r.noise = .995*r.noise + .005*amp
	}
	r.ring[r.ringPos] = p
	r.ringPos = (r.ringPos + 1) % len(r.ring)
	if r.ringCount < len(r.ring) {
		r.ringCount++
	}
	return &p, nil
}
func (r *router) activate(w wakeEvent, now time.Time, permit bool) bool {
	if !permit || r.mode != "idle" || !r.have || w.epoch != r.epoch || r.last-w.seq > preRollFrames-1 || now.Before(r.cooldown) {
		return false
	}
	r.mode = "record"
	r.wakes++
	r.samples = make([]int16, 0, maxCaptureFrames*frameSamples)
	r.threshold = math.Max(50, r.noise*2.8)
	// Only frames collected after the detector's wake event sequence. No pre-wake audio sent.
	for i := 0; i < r.ringCount; i++ {
		p := r.ring[(r.ringPos-r.ringCount+i+len(r.ring))%len(r.ring)]
		if p.epoch == w.epoch && p.seq-w.seq > 0 && p.seq-w.seq < preRollFrames {
			_ = r.capture(p, now)
		}
	}
	clear(r.ring[:])
	r.ringCount = 0
	return r.mode == "record"
}
func (r *router) capture(p frame, now time.Time) []byte {
	r.frames++
	amp := rms(p.pcm)
	if amp >= r.threshold {
		r.voiced++
		r.silence = 0
	} else {
		r.silence++
	}
	if len(r.samples) < maxCaptureFrames*frameSamples {
		r.samples = append(r.samples, p.pcm[:]...)
	}
	if r.frames >= 300 && r.voiced < 12 {
		r.complete(now)
		return nil
	}
	if r.frames >= maxCaptureFrames || (r.voiced >= 12 && r.silence >= 75) {
		if r.voiced < 12 {
			r.complete(now)
			return nil
		}
		b := wav(r.samples)
		clear(r.samples)
		r.samples = nil
		r.mode = "dispatch"
		return b
	}
	return nil
}
