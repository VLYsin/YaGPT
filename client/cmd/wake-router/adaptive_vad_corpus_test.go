package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalPublicVADEval(t *testing.T) {
	if os.Getenv("YAGPT_VAD_EVALUATE_PUBLIC") != "1" {
		t.Skip("optional public/synthetic fixtures")
	}
	type meter struct{ n, hit, early, cap int }
	for _, set := range []string{"neutral", "whisper", "quiet", "FLEURS", "noise"} {
		for _, gain := range []float64{1, .05, .01} {
			var results [2]meter
			paths, _ := filepath.Glob("/tmp/ya-asr-wave7-bench/*_" + set + ".wav")
			if set == "neutral" {
				paths = []string{"/tmp/ya-asr-wave7-bench/clock_neutral.wav", "/tmp/ya-asr-wave7-bench/timer_neutral.wav", "/tmp/ya-asr-wave7-bench/weather_neutral.wav"}
			}
			if set == "FLEURS" {
				paths, _ = filepath.Glob("/tmp/yagpt-fleurs-pcm/*.pcm")
			}
			if set == "noise" {
				if gain != 1 {
					continue
				}
				paths = make([]string, 120)
			}
			if len(paths) == 0 {
				t.Fatal("missing fixtures", set)
			}
			for idx, path := range paths {
				var data []byte
				if set != "noise" {
					var err error
					data, err = os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					if filepath.Ext(path) == ".wav" {
						k := bytes.Index(data, []byte("data"))
						if k < 0 {
							t.Fatal(path)
						}
						data = data[k+8:]
					}
				}
				rng := rand.New(rand.NewSource(int64(idx + 19)))
				var vad adaptiveVAD
				var done [2]bool
				var count, gaps [2]int
				for frame := 0; frame < 600; frame++ {
					var p [frameSamples]int16
					for j := range p {
						k := (frame*frameSamples + j) * 2
						if k+1 < len(data) {
							p[j] = int16(math.Round(gain * float64(int16(binary.LittleEndian.Uint16(data[k:])))))
						}
						if set == "noise" {
							s := float64(frame*frameSamples + j)
							x := rng.Float64()*2 - 1
							switch idx % 6 {
							case 0:
								p[j] = 0
							case 1:
								p[j] = int16(40 * x)
							case 2:
								p[j] = int16(420 * math.Sin(s*2*math.Pi*128/16000))
							case 3:
								if frame%16 == 3 && j == 130 {
									p[j] = 29000
								}
							case 4:
								p[j] = int16(110*x + 90*math.Sin(s*2*math.Pi*52/16000))
							case 5:
								p[j] = int16((60 + 50*math.Sin(s*2*math.Pi*4/16000)) * x)
							}
						}
					}
					for m, on := range []bool{rms(p) >= 112, vad.Speech(p)} {
						if done[m] {
							continue
						}
						if on {
							count[m]++
							gaps[m] = 0
						} else {
							gaps[m]++
						}
						n := frame + 1
						if n >= 300 && count[m] < 12 {
							done[m] = true
							continue
						}
						if n == 600 || (count[m] >= 12 && gaps[m] >= 75) {
							done[m] = true
							if count[m] >= 12 {
								results[m].hit++
								if n == 600 {
									results[m].cap++
								} else if n*320 < len(data) {
									results[m].early++
								}
							}
						}
					}
					if done[0] && done[1] {
						break
					}
				}
				for i := range results {
					results[i].n++
				}
			}
			fmt.Printf("set=%s gain=%v baseline=%+v adaptive=%+v\n", set, gain, results[0], results[1])
		}
	}
}
