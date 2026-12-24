package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestAlarmTonePCM(t *testing.T) {
	original := alarmWAV()
	seen := [][]byte{original}
	for _, name := range []string{"soft", "gentle", "classic", "bright"} {
		b := alarmToneWAV(name)
		if !validAlarmTone(name) || len(b) != len(original) || !bytes.Equal(b[:44], original[:44]) {
			t.Fatal(name, "bad WAV header/length")
		}
		for _, prev := range seen {
			if bytes.Equal(b, prev) {
				t.Fatal(name, "duplicate pattern")
			}
		}
		seen = append(seen, b)
		peak := 0
		for i := 44; i < len(b); i += 2 {
			v := int(int16(binary.LittleEndian.Uint16(b[i:])))
			peak = max(peak, v, -v)
		}
		if peak < 10000 || peak > 14000 {
			t.Fatal(name, "unexpected peak", peak)
		}
		for _, n := range tonePatterns[name] {
			for _, frame := range []int{n.start * 16, (n.start+n.length)*16 - 1} {
				if binary.LittleEndian.Uint16(b[44+2*frame:]) != 0 {
					t.Fatal(name, "nonzero note edge")
				}
			}
		}
	}
	if !bytes.Equal(alarmToneWAV(""), alarmToneWAV("soft")) || !bytes.Equal(alarmToneWAV("default"), alarmToneWAV("soft")) {
		t.Fatal("default tone is not soft")
	}
	if !bytes.Equal(alarmToneWAV("not-a-tone"), original) {
		t.Fatal("unknown tone fallback changed")
	}
	if validAlarmTone("not-a-tone") || !validAlarmTone("") || !validAlarmTone("default") {
		t.Fatal("validation")
	}
}
