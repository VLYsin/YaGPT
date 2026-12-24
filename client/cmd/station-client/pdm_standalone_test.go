package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"testing"
)

func pdmFixture(frames int, hz float64) []byte {
	b := make([]byte, frames*pdmChannels*2)
	for i := 0; i < frames; i++ {
		binary.LittleEndian.PutUint16(b[i*16:], uint16(int16(10000*math.Sin(2*math.Pi*hz*float64(i)/pdmRate))))
		for ch := 1; ch < pdmChannels; ch++ {
			binary.LittleEndian.PutUint16(b[i*16+ch*2:], 30000)
		}
	}
	return b
}
func rms16(b []byte) float64 {
	var sum float64
	n := 0
	for i := 44 + 2*64; i < len(b); i += 2 {
		v := float64(int16(binary.LittleEndian.Uint16(b[i:])))
		sum += v * v
		n++
	}
	return math.Sqrt(sum / float64(n))
}
func TestStandalonePDMDecimation(t *testing.T) {
	for _, tc := range []struct{ hz, min, max float64 }{{1000, 6500, 7500}, {15000, 0, 100}} {
		b, e := pdmToWAV(context.Background(), bytes.NewReader(pdmFixture(4800, tc.hz)), 4800)
		if e != nil || !validWAV(b, true) || len(b) != 44+3200 {
			t.Fatal(e, len(b))
		}
		if rms := rms16(b); rms < tc.min || rms > tc.max {
			t.Fatalf("hz %.0f RMS %.2f outside %.0f-%.0f", tc.hz, rms, tc.min, tc.max)
		}
	}
}
func TestStandalonePDMRejectsTruncationAndCancellation(t *testing.T) {
	if _, e := pdmToWAV(context.Background(), bytes.NewReader(make([]byte, 47)), 3); e == nil {
		t.Fatal("truncation")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := pdmToWAV(ctx, bytes.NewReader(make([]byte, 48)), 3); e == nil {
		t.Fatal("cancel")
	}
	if _, e := pdmToWAV(context.Background(), bytes.NewReader(nil), 10*pdmRate+3); e == nil {
		t.Fatal("oversize")
	}
}
