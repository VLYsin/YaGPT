package main

import "math"

// adaptiveVAD belongs to one explicitly activated capture; never reuse it across
// turns. Speech is a frame-level hint, not a transfer authorization.
type adaptiveVAD struct {
	floor, level float64
	recent, run  int
}

func (v *adaptiveVAD) Speech(p [frameSamples]int16) bool {
	var sum, squares, ds int64
	for i, s := range p {
		x := int64(s)
		sum += x
		squares += x * x
		if i > 0 {
			d := x - int64(p[i-1])
			ds += d * d
		}
	}
	// Center each frame: microphone bias is not evidence of speech.
	power := float64(squares) - float64(sum)*float64(sum)/frameSamples
	if power < 0 {
		power = 0
	}
	a := math.Sqrt(power / frameSamples)
	if v.floor == 0 {
		v.floor = math.Max(6, math.Min(48, a))
		v.level = a
	}
	threshold := math.Max(12, 1.65*v.floor)
	// Track envelope changes rather than admitting a loud stationary fan
	// at startup. The short expiry limits credit from individual clicks.
	change := a > v.level*1.35+3 || a*1.35+3 < v.level
	if change {
		v.recent = 7
	} else if v.recent > 0 {
		v.recent--
	}
	v.level += 0.30 * (a - v.level)
	// Reject near-DC/low-frequency rumble and extreme HF chatter.
	shaped := float64(ds) > .003*power && float64(ds) < 3.3*power
	if a >= threshold && shaped && v.recent > 0 {
		v.run++
	} else {
		v.run = 0
	}
	if a < v.floor {
		v.floor += .2 * (a - v.floor)
	} else if v.run == 0 {
		v.floor += .008 * (math.Min(a, 96) - v.floor)
	}
	v.floor = math.Max(6, math.Min(v.floor, 96))
	return v.run >= 4
}
