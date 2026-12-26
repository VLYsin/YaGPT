package spotter

import (
	"errors"
	"math"
	"os"
	"testing"
)

const testModel = "../../../core/scripts/wake-custom/model.tflite"

func signal() []int16 {
	pcm := make([]int16, 32000)
	for i := range pcm {
		if i/371%4 != 0 {
			pcm[i] = int16((int64(i)*73+int64(i)*int64(i)*31)%6001 - 3000)
		}
	}
	return pcm
}

func TestModelIdentity(t *testing.T) {
	raw, err := os.ReadFile(testModel)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 1
	for _, b := range [][]byte{raw, raw[:32], nil} {
		if _, err = load(b); !errors.Is(err, errModel) {
			t.Fatal("unverified model accepted")
		}
	}
}

func TestReferenceFeaturesAndStreamingPeaks(t *testing.T) {
	// Reference: wake-tflite.py, 5-frame smoothing, identical deterministic PCM.
	pcm := signal()
	f := features((*[frameSize]int16)(pcm[2*hop:]))
	for i, want := range map[int]float64{0: 15.2382917, 3: 16.0257187, 7: 17.8571339, 10: 19.0628929, 26: 22.1944256, 32: 23.2569065, 38: 23.7918930, 39: 23.9576626} {
		if math.Abs(float64(f[i])-want) > 0.0001 || f[i] != f[i+mels] {
			t.Fatalf("feature %d: %v expected %v", i, f[i], want)
		}
	}
	d, err := Load(testModel)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []int{1, 160, 511, len(pcm)} {
		d.Reset()
		if got := d.Result(); got.Kind != "" || got.Class != -1 {
			t.Fatalf("stale detection: %+v", got)
		}
		for i := 0; i < len(pcm); i += step {
			d.Push(pcm[i:min(len(pcm), i+step)])
		}
		want := [classes]float64{0, .003598764, .059248947, .14068979, .030011646, .03486732}
		for i, peak := range d.complete {
			if math.Abs(float64(peak)-want[i]) > 0.0001 {
				t.Fatalf("chunk %d class %d: got %.7f want %.7f", step, i, peak, want[i])
			}
		}
		if r := d.Result(); r.Class != 3 || r.Kind != "" {
			t.Fatalf("sub-threshold peak activated: %+v", r)
		}
	}
	d.Reset()
	d.Push(make([]int16, 16000))
	if r := d.Result(); r.Kind != "" || r.Score > 0.001 {
		t.Fatalf("silence: %+v", r)
	}
}

func TestClassThresholds(t *testing.T) {
	d := Detector{frames: 6}
	for i, kind := range []string{"gemini", "gpt", "stop", "snooze", "resume"} {
		d.complete = [classes]float32{1}
		d.complete[i+1] = cutoffs[i+1]
		if got := d.Result(); got.Kind != kind || got.Class != i+1 {
			t.Fatalf("class %d: %+v", i+1, got)
		}
	}
	d.complete = [classes]float32{1, .49, .54, .48, .41, .69}
	if got := d.Result(); got.Kind != "snooze" {
		t.Fatal("stronger sub-threshold class masked command")
	}
}

func BenchmarkPush10ms(b *testing.B) {
	d, err := Load(testModel)
	if err != nil {
		b.Fatal(err)
	}
	buf := signal()[:hop]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.Push(buf)
	}
}
