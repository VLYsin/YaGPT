package main

import (
	"math"
	"math/rand"
	"testing"
)

func TestAdaptiveVADPostActivation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		min, max int
	}{
		{"quiet syllables", 24, 160}, {"stationary fan", 0, 0}, {"steady background noise", 0, 0}, {"impulses", 0, 0}, {"near silence", 0, 0}, {"dc", 0, 0}, {"quiet with gaps", 16, 160},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var vad adaptiveVAD
			rng := rand.New(rand.NewSource(42))
			count := 0
			for n := 0; n < 160; n++ {
				var p [frameSamples]int16
				for j := range p {
					k := float64(n*frameSamples + j)
					s := math.Sin(2 * math.Pi * 260 * k / 16000)
					switch tc.name {
					case "quiet syllables", "quiet with gaps":
						amp := 38 + 32*math.Sin(2*math.Pi*k/2400)
						p[j] = int16(amp*s + amp*.4*(rng.Float64()-.5))
						if tc.name == "quiet with gaps" && n%39 < 4 {
							p[j] = 0
						}
					case "stationary fan":
						p[j] = int16(410 * s)
					case "steady background noise":
						p[j] = int16(120 * (rng.Float64() - .5))
					case "impulses":
						if n%10 == 0 && j == 65 {
							p[j] = 30000
						}
					case "near silence":
						p[j] = int16(4 * s)
					case "dc":
						p[j] = 2000
					}
				}
				if vad.Speech(p) {
					count++
				}
			}
			if count < tc.min || count > tc.max {
				t.Errorf("accepted %d frames, want [%d,%d]", count, tc.min, tc.max)
			}
		})
	}
}
