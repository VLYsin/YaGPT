// Package spotter runs only the bundled YaGPT wake-custom streaming CNN.
// The model hash fixes both the topology and tensor offsets. No native runtime,
// general TFLite parser or embedded copy of the model is required.
package spotter

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"os"
	"syscall"
)

const (
	width   = 64
	classes = 6
	smooth  = 5
	chunk   = 6
)

var labels = [classes]string{"", "gemini", "gpt", "stop", "snooze", "resume"}
var cutoffs = [classes]float32{0, 0.5, 0.55, 0.5, 0.4, 0.7}

type layer struct{ weights, bias []float32 }

type model struct {
	dense [10]layer
	taps  [7][][width]float32
}

// Detector belongs to one microphone reader. Reset it between utterances.
type Detector struct {
	net             *model
	samples         [frameSize]int16
	n, frames       int
	history         [7][33][width]float32
	recent          [smooth][classes]float32
	peaks, complete [classes]float32
}

type Result struct {
	Kind      string  `json:"kind"`
	Class     int     `json:"class"`
	Score     float32 `json:"score"`
	Threshold float32 `json:"threshold"`
}

var errModel = errors.New("expected the bundled YaGPT wake-custom model.tflite")

func Load(path string) (*Detector, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != modelSize {
		return nil, errModel
	}
	data := make([]byte, modelSize)
	if _, err = io.ReadFull(file, data); err != nil {
		return nil, err
	}
	return load(data)
}

func load(data []byte) (*Detector, error) {
	digest := sha256.Sum256(data)
	if len(data) != modelSize || hex.EncodeToString(digest[:]) != modelSHA {
		return nil, errModel
	}
	// Addresses are used only after exact model identification.
	read := func(dst []float32, offset int) {
		for i := range dst {
			dst[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[offset+4*i:]))
		}
	}
	net := new(model)
	for i, offsets := range denseOffsets {
		in, out := width, width
		if i == 0 {
			in = 2 * mels
		}
		if i == 9 {
			out = classes
		}
		l := layer{make([]float32, in*out), make([]float32, out)}
		read(l.weights, offsets[0])
		read(l.bias, offsets[1])
		net.dense[i] = l
	}
	for i, offsets := range tapOffsets {
		net.taps[i] = make([][width]float32, len(offsets))
		for j, off := range offsets {
			read(net.taps[i][j][:], off)
		}
	}
	return &Detector{net: net}, nil
}

func (d *Detector) Reset() { *d = Detector{net: d.net} }

func (l *layer) apply(x, dst []float32, relu bool) {
	for i, b := range l.bias {
		row := l.weights[i*len(x) : (i+1)*len(x)]
		sum := b
		for j, w := range row {
			sum += x[j] * w
		}
		if relu && sum < 0 {
			sum = 0
		}
		dst[i] = sum
	}
}

func (d *Detector) step(input [2 * mels]float32) [classes]float32 {
	var x [width]float32
	d.net.dense[0].apply(input[:], x[:], true)
	for i, taps := range d.net.taps {
		hist := &d.history[i]
		pos := d.frames % len(taps)
		hist[pos] = x
		var y, z [width]float32
		for j := range taps {
			pos = (pos + 1) % len(taps)
			for ch, a := range hist[pos] {
				y[ch] += a * taps[j][ch]
			}
		}
		d.net.dense[i+1].apply(y[:], z[:], true)
		if i == 0 {
			x = z
		} else {
			for k := range x {
				x[k] += z[k]
			}
		}
	}
	var head [width]float32
	var p [classes]float32
	d.net.dense[8].apply(x[:], head[:], true)
	d.net.dense[9].apply(head[:], p[:], false)
	top := p[0]
	for _, v := range p[1:] {
		top = max(top, v)
	}
	var total float32
	for i, v := range p {
		p[i] = float32(math.Exp(float64(v - top)))
		total += p[i]
	}
	for i := range p {
		p[i] /= total
	}
	return p
}

// Push consumes a chunk of 16 kHz mono PCM16 without retaining the caller's
// buffer. Only complete six-frame windows count, matching the reference runner.
func (d *Detector) Push(pcm []int16) {
	for len(pcm) > 0 {
		n := copy(d.samples[d.n:], pcm)
		d.n += n
		pcm = pcm[n:]
		if d.n < frameSize {
			break
		}
		d.recent[d.frames%smooth] = d.step(features(&d.samples))
		copy(d.samples[:], d.samples[hop:])
		d.n = frameSize - hop
		d.frames++
		for i := 1; i < classes; i++ {
			var sum float32
			for j := range d.recent {
				sum += d.recent[j][i]
			}
			d.peaks[i] = max(d.peaks[i], sum/smooth)
		}
		if d.frames%chunk == 0 {
			d.complete = d.peaks
		}
	}
}

// Result returns the strongest eligible class, never filler. A sub-threshold
// peak is useful for diagnostics but cannot start a turn.
func (d *Detector) Result() Result {
	best := Result{Class: -1}
	if d.frames < chunk {
		return best
	}
	for i := 1; i < classes; i++ {
		score := d.complete[i]
		hit := score >= cutoffs[i]
		if best.Class < 0 || (hit && best.Kind == "") || (hit == (best.Kind != "") && score > best.Score) {
			best = Result{Class: i, Score: score, Threshold: cutoffs[i]}
			if hit {
				best.Kind = labels[i]
			}
		}
	}
	return best
}
