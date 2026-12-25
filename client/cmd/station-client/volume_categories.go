package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type categoryVolumes struct {
	Music  int `json:"music"`
	Alarm  int `json:"alarm"`
	Speech int `json:"speech"`
	Timer  int `json:"timer"`
}

var categoryVolumesMu sync.Mutex

func defaultCategoryVolumes() categoryVolumes {
	return categoryVolumes{Music: 100, Alarm: 30, Speech: 100, Timer: 30}
}

func validCategoryVolume(v int) bool { return v >= 0 && v <= 100 }

func loadCategoryVolumes(dir string) (categoryVolumes, error) {
	v := defaultCategoryVolumes()
	if dir == "" {
		return v, nil
	}
	path := filepath.Join(dir, "volumes.json")
	st, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return v, nil
	}
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 4096 {
		return v, errors.New("invalid category volume store")
	}
	raw, e := os.ReadFile(path)
	if e != nil || len(raw) > 4096 {
		return v, errors.New("invalid category volume store")
	}
	got := defaultCategoryVolumes()
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&got) != nil || !validCategoryVolume(got.Music) || !validCategoryVolume(got.Alarm) || !validCategoryVolume(got.Speech) || !validCategoryVolume(got.Timer) {
		return v, errors.New("invalid category volume store")
	}
	return got, nil
}

func saveCategoryVolumes(dir string, v categoryVolumes) error {
	if dir == "" || !validCategoryVolume(v.Music) || !validCategoryVolume(v.Alarm) || !validCategoryVolume(v.Speech) || !validCategoryVolume(v.Timer) {
		return errors.New("invalid category volume")
	}
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	return atomicWrite(filepath.Join(dir, "volumes.json"), b)
}

func categoryVolume(dir, target string) int {
	if target != "music" && target != "alarm" && target != "speech" && target != "timer" {
		return 100
	}
	v, e := loadCategoryVolumes(dir)
	if e != nil {
		return 100
	}
	switch target {
	case "music":
		return v.Music
	case "alarm":
		return v.Alarm
	case "timer":
		return v.Timer
	default:
		return v.Speech
	}
}

func updateCategoryVolume(dir, op, target string, value *int) (msg string, valueNow int, err error) {
	if dir == "" || (target != "music" && target != "alarm" && target != "speech" && target != "timer") {
		return "", 0, errors.New("invalid volume target")
	}
	categoryVolumesMu.Lock()
	defer categoryVolumesMu.Unlock()
	v, e := loadCategoryVolumes(dir)
	if e != nil {
		v = defaultCategoryVolumes()
	}
	get := func() int {
		switch target {
		case "music":
			return v.Music
		case "alarm":
			return v.Alarm
		case "timer":
			return v.Timer
		default:
			return v.Speech
		}
	}
	set := func(n int) {
		switch target {
		case "music":
			v.Music = n
		case "alarm":
			v.Alarm = n
		case "timer":
			v.Timer = n
		default:
			v.Speech = n
		}
	}
	label := map[string]string{"music": "музыки", "alarm": "будильника", "speech": "ассистента", "timer": "таймера"}[target]
	switch op {
	case "volume_get":
		return fmt.Sprintf("Громкость %s: %d процентов.", label, get()), get(), nil
	case "volume_set":
		if value == nil || *value < 0 || *value > 100 {
			return "", 0, errors.New("invalid volume value")
		}
		set(*value)
	case "volume_up", "volume_down":
		step := 10
		if value != nil {
			if *value < 1 || *value > 20 {
				return "", 0, errors.New("invalid relative volume")
			}
			step = *value
		}
		n := get()
		if op == "volume_up" {
			n += step
		} else {
			n -= step
		}
		if n < 0 {
			n = 0
		}
		if n > 100 {
			n = 100
		}
		set(n)
	default:
		return "", 0, errors.New("unsupported volume operation")
	}
	if e = saveCategoryVolumes(dir, v); e != nil {
		return "", 0, e
	}
	return fmt.Sprintf("Громкость %s установлена на %d процентов.", label, get()), get(), nil
}

// scaleWAVPCM returns a copy with 16-bit PCM samples attenuated. Non-PCM16
// containers are returned unchanged rather than corrupted.
func scaleWAVPCM(b []byte, percent int) []byte {
	if percent >= 100 || len(b) < 44 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return b
	}
	if percent < 0 {
		percent = 0
	}
	out := append([]byte(nil), b...)
	pos := 12
	pcm, bits := false, 0
	for pos+8 <= len(out) {
		id := string(out[pos : pos+4])
		n := int(binary.LittleEndian.Uint32(out[pos+4 : pos+8]))
		start := pos + 8
		if n < 0 || start+n > len(out) {
			break
		}
		if id == "fmt " && n >= 16 {
			pcm = binary.LittleEndian.Uint16(out[start:start+2]) == 1
			bits = int(binary.LittleEndian.Uint16(out[start+14 : start+16]))
		}
		if id == "data" {
			if pcm && bits == 16 {
				gain := float64(percent) / 100
				for i := start; i+1 < start+n; i += 2 {
					s := int16(binary.LittleEndian.Uint16(out[i : i+2]))
					r := math.Round(float64(s) * gain)
					if r > 32767 {
						r = 32767
					} else if r < -32768 {
						r = -32768
					}
					binary.LittleEndian.PutUint16(out[i:i+2], uint16(int16(r)))
				}
			}
			return out
		}
		pos = start + n + n%2
	}
	return out
}

func playAtVolume(ctx context.Context, b []byte, percent int) error {
	return play(ctx, scaleWAVPCM(b, percent))
}

// speechGainPercent maps a user-facing speech volume to a linear PCM gain.
// Human loudness is roughly logarithmic, so 30% -> 9% amplitude (-21 dB),
// 50% -> 25% (-12 dB), 100% -> 100%. Alarm/timer tones keep linear scaling.
func speechGainPercent(percent int) int {
	if percent <= 0 {
		return 0
	}
	if percent >= 100 {
		return 100
	}
	return percent * percent / 100
}

func playSpeechAtVolume(ctx context.Context, b []byte, percent int) error {
	return playAtVolume(ctx, b, speechGainPercent(percent))
}

func gstMusicPipelineFor(mimeType string, percent int) string {
	mpeg := []string{"fdsrc", "fd=0", "!", "mpegaudioparse", "!", "mpg123audiodec", "!", "audioconvert", "!", "audioresample"}
	if mimeType == "audio/mp4" {
		// Firmware GStreamer includes qtdemux, aacparse and faad (no Matroska demuxer).
		mpeg = []string{"fdsrc", "fd=0", "!", "qtdemux", "!", "aacparse", "!", "faad", "!", "audioconvert", "!", "audioresample"}
	} else if mimeType != "" && mimeType != "audio/mpeg" {
		mpeg = []string{"fdsrc", "fd=0", "!", "mpegaudioparse", "!", "mpg123audiodec", "!", "audioconvert", "!", "audioresample"}
	}
	if percent < 0 {
		percent = 100
	}
	pipe := strings.Join(mpeg, " ")
	if percent < 100 {
		pipe += fmt.Sprintf(" ! volume volume=%.4f", float64(percent)/100)
	}
	return pipe + " ! alsasink device=default"
}

func gstMusicPipeline(percent int) string {
	return gstMusicPipelineFor("audio/mpeg", percent)
}
