package main

// Q15 windowed sinc anti-alias low-pass, 48 kHz to 16 kHz.
var firCoefficients = [...]int32{50, 13, -64, -146, -124, 100, 434, 541, 82, -864, -1586, -1065, 1259, 4848, 8155, 9502, 8155, 4848, 1259, -1065, -1586, -864, 82, 541, 434, 100, -124, -146, -64, 13, 50}

type decimator struct {
	hist       [31]int32
	pos, phase int
}

func (d *decimator) reset() { *d = decimator{} }
func (d *decimator) convert(in [480]int16) (out [160]int16) {
	j := 0
	for _, v := range in {
		d.hist[d.pos] = int32(v)
		d.pos = (d.pos + 1) % 31
		d.phase++
		if d.phase != 3 {
			continue
		}
		d.phase = 0
		var acc int64
		for k, c := range firCoefficients {
			idx := (d.pos + 30 - k) % 31
			acc += int64(c) * int64(d.hist[idx])
		}
		x := acc >> 15
		if x > 32767 {
			x = 32767
		}
		if x < -32768 {
			x = -32768
		}
		out[j] = int16(x)
		j++
	}
	return
}
