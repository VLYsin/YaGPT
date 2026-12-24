package main

import (
	"encoding/binary"
	"math"
	"testing"
)

func pcmFromInt16(vals ...int16) []byte {
	out := make([]byte, len(vals)*2)
	for i, v := range vals {
		binary.LittleEndian.PutUint16(out[i*2:], uint16(v))
	}
	return out
}

func pcmTone(hz float64, n int, amp float64) []byte {
	out := make([]byte, n*2)
	for i := 0; i < n; i++ {
		v := int16(math.Round(amp * math.Sin(2*math.Pi*hz*float64(i)/float64(bridgeRate))))
		binary.LittleEndian.PutUint16(out[i*2:], uint16(v))
	}
	return out
}

func pcmPeak(p []byte) int {
	peak := 0
	for i := 0; i+1 < len(p); i += 2 {
		v := int(int16(binary.LittleEndian.Uint16(p[i:])))
		if v < 0 {
			v = -v
		}
		if v > peak {
			peak = v
		}
	}
	return peak
}

func TestSpeechLimiterRaisesQuietSpeech(t *testing.T) {
	in := pcmFromInt16(1000, -1000, 800, -800)
	out := limitSpeechPCM(in, bridgeRate)
	if len(out) != len(in) {
		t.Fatalf("length changed: %d != %d", len(out), len(in))
	}
	if pcmPeak(in) != 1000 {
		t.Fatal("input mutated")
	}
	if got := pcmPeak(out); got < 1900 || got > 2000 {
		t.Fatalf("quiet speech not raised: peak=%d", got)
	}
}

func TestSpeechLimiterCapsLoudSpeech(t *testing.T) {
	in := pcmFromInt16(30000, -30000, 30000, -30000)
	out := limitSpeechPCM(in, bridgeRate)
	if peak := pcmPeak(out); peak > 31129 {
		t.Fatalf("ceiling exceeded: %d", peak)
	}
}

func TestSpeechLimiterRestoresOnlyDuringSilence(t *testing.T) {
	l := newSpeechLimiter(bridgeGainDB, bridgeRate, 1)
	// Block of loud speech drops the gain.
	l.process(pcmFromInt16(30000, -30000))
	gainAfterLoud := l.gain
	if gainAfterLoud >= l.maxGain {
		t.Fatal("loud block did not reduce gain")
	}
	// A non-silent quiet block must not reset the gain to maximum.
	l.process(pcmFromInt16(50, -50))
	if l.gain >= l.maxGain {
		t.Fatal("gain restored on an active block")
	}
	// 120 ms of digital silence restores the gain.
	for i := 0; i < 7; i++ {
		l.process(make([]byte, 640))
	}
	if l.gain != l.maxGain {
		t.Fatalf("gain not restored after silence: %v", l.gain)
	}
}

func TestProbeVerdict(t *testing.T) {
	if r := probeVerdict("src", make([]byte, bridgeRate*2)); r.OK || r.PeakRMS != 0 {
		t.Fatalf("silence accepted as route: %+v", r)
	}
	tone := pcmTone(440, bridgeRate*8/10, 12000)
	r := probeVerdict("yagpt_voice_input_mic", tone)
	if !r.OK || r.PeakRMS < bridgeOnsetRMS || r.Source != "yagpt_voice_input_mic" {
		t.Fatalf("tone not detected: %+v", r)
	}
}

func TestProbeToneWAV(t *testing.T) {
	pcm := probeTonePCM(bridgeRate, 400)
	if len(pcm) != bridgeRate*2*400/1000 {
		t.Fatalf("unexpected length: %d", len(pcm))
	}
	if err := validWav(encodePCMWAV(pcm, bridgeRate), true); err != nil {
		t.Fatal(err)
	}
}
