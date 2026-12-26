package spotter

import (
	"math"
	"math/bits"
)

const (
	frameSize = 400 // 25 ms at 16 kHz
	hop       = 160
	fftSize   = 512
	mels      = 40
)

type filterBank struct {
	window [frameSize]float32
	roots  [fftSize / 2]complex128
	bins   [mels + 2]int
}

func makeFilterBank() filterBank {
	var f filterBank
	for i := range f.window {
		f.window[i] = float32(math.Pow(0.5-0.5*math.Cos(2*math.Pi*float64(i)/(frameSize-1)), 0.85))
	}
	for i := range f.roots {
		sn, cs := math.Sincos(-2 * math.Pi * float64(i) / fftSize)
		f.roots[i] = complex(cs, sn)
	}
	low, high := math.Log1p(20.0/700), math.Log1p(8000.0/700)
	for i := range f.bins {
		hz := 700 * math.Expm1(low+(high-low)*float64(i)/(mels+1))
		f.bins[i] = int((fftSize + 1) * hz / 16000)
	}
	return f
}

var bank = makeFilterBank()

// Match wake-tflite.py:fbank: remove DC, pre-emphasize, window, FFT and
// take log powers of the triangular mel filters. Both inputs use the same lane.
func features(samples *[frameSize]int16) [2 * mels]float32 {
	var sum int
	for _, v := range samples {
		sum += int(v)
	}
	mean := float32(sum) / frameSize
	var fft [fftSize]complex128
	var prev float32
	for i, s := range samples {
		x := float32(s) - mean
		y := x - 0.97*prev
		if i == 0 {
			y = 0.03 * x
		}
		prev = x
		fft[bits.Reverse16(uint16(i))>>(16-9)] = complex(float64(y*bank.window[i]), 0)
	}
	for half := 1; half < fftSize; half *= 2 {
		span := half * 2
		for start := 0; start < fftSize; start += span {
			for j := 0; j < half; j++ {
				a := fft[start+j]
				b := fft[start+j+half] * bank.roots[j*(fftSize/span)]
				fft[start+j], fft[start+j+half] = a+b, a-b
			}
		}
	}
	var power [fftSize/2 + 1]float64
	for i := range power {
		v := fft[i]
		power[i] = real(v)*real(v) + imag(v)*imag(v)
	}
	var out [2 * mels]float32
	for i := range mels {
		a, b, c := bank.bins[i], bank.bins[i+1], bank.bins[i+2]
		var energy float64
		for k := a; k < b; k++ {
			energy += power[k] * float64(k-a) / float64(b-a)
		}
		for k := b; k < c; k++ {
			energy += power[k] * float64(c-k) / float64(c-b)
		}
		out[i] = float32(math.Log(max(energy, 1e-10)))
		out[i+mels] = out[i]
	}
	return out
}
