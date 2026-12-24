package main

import (
	"encoding/binary"
	"math"
)

// speechLimiter ports the peak-limited gain from the community voice bridge:
// quiet replies are raised up to maxGain, loud ones are kept under a ceiling
// with lookahead on the current block, and the gain recovers only during
// digital silence so speech does not pump.
type speechLimiter struct {
	maxGain       float64
	gain          float64
	ceiling       float64
	silentSamples int
	silenceReset  int
}

const (
	bridgeGainDB       = 6.0
	bridgeGainCeiling  = 0.95
	bridgeGainRestore  = 0.08
	bridgeGainSilence  = 0.12 // seconds of digital silence before restoring
	bridgeGainQuietRMS = 4    // samples at or below this absolute value count as silence
)

func newSpeechLimiter(gainDB float64, rate, channels int) *speechLimiter {
	if gainDB < 0 {
		gainDB = 0
	}
	if gainDB > 12 {
		gainDB = 12
	}
	maxGain := math.Pow(10, gainDB/20)
	return &speechLimiter{
		maxGain:      maxGain,
		gain:         maxGain,
		ceiling:      math.Round(32767 * bridgeGainCeiling),
		silenceReset: int(math.Round(float64(rate*channels) * bridgeGainSilence)),
	}
}

// process returns a new PCM buffer with the limiter applied; input is not modified.
func (l *speechLimiter) process(pcm []byte) []byte {
	n := len(pcm) / 2
	if n == 0 {
		return pcm
	}
	out := make([]byte, n*2)
	var peak int
	for i := 0; i < n; i++ {
		v := int(int16(binary.LittleEndian.Uint16(pcm[i*2:])))
		if v < 0 {
			v = -v
		}
		if v > peak {
			peak = v
		}
	}
	if peak <= bridgeGainQuietRMS {
		l.silentSamples += n
		if l.silentSamples >= l.silenceReset && l.gain < l.maxGain {
			l.gain = l.maxGain
		}
	} else {
		l.silentSamples = 0
	}
	target := l.maxGain
	if peak > 0 {
		if t := l.ceiling / float64(peak); t < target {
			target = t
		}
	}
	l.gain = math.Min(target, l.gain+(l.maxGain-l.gain)*bridgeGainRestore)
	for i := 0; i < n; i++ {
		v := float64(int16(binary.LittleEndian.Uint16(pcm[i*2:]))) * l.gain
		if v > l.ceiling {
			v = l.ceiling
		} else if v < -l.ceiling {
			v = -l.ceiling
		}
		binary.LittleEndian.PutUint16(out[i*2:], uint16(int16(math.Round(v))))
	}
	return out
}

// limitSpeechPCM applies the bridge reply limiter to mono PCM16 at rate.
func limitSpeechPCM(pcm []byte, rate int) []byte {
	return newSpeechLimiter(bridgeGainDB, rate, 1).process(pcm)
}
