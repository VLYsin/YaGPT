package main

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type alarmNote struct{ start, length, hz int }

var tonePatterns = map[string][]alarmNote{
	"soft":    {{0, 260, 392}, {300, 260, 494}, {600, 260, 587}, {900, 300, 659}, {1300, 300, 784}},
	"gentle":  {{0, 350, 392}, {500, 450, 494}, {1120, 550, 523}},
	"classic": {{0, 160, 660}, {230, 160, 660}, {800, 160, 660}, {1030, 160, 660}},
	"bright":  {{0, 140, 740}, {160, 160, 880}, {350, 200, 988}, {910, 140, 740}, {1070, 160, 880}, {1260, 200, 988}},
}

func validAlarmTone(name string) bool {
	_, ok := tonePatterns[name]
	return name == "" || name == "default" || ok
}

// alarmToneWAV returns local PCM only. Caller owns the existing playback lock.
func alarmToneWAV(name string) []byte {
	if name == "" || name == "default" {
		name = "soft"
	}
	notes, ok := tonePatterns[name]
	if !ok {
		return alarmWAV()
	}
	const rate = 16000
	const frames = rate * 2
	b := make([]byte, 44+2*frames)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], rate)
	binary.LittleEndian.PutUint32(b[28:], rate*2)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], frames*2)
	for _, n := range notes {
		start := n.start * (rate / 1000)
		length := n.length * (rate / 1000)
		for i := 0; i < length && start+i < frames; i++ {
			envelope := min(1.0, float64(i)/240, float64(length-1-i)/480)
			sample := int16(math.Sin(float64(i)*2*math.Pi*float64(n.hz)/rate) * envelope * 13000)
			binary.LittleEndian.PutUint16(b[44+2*(start+i):], uint16(sample))
		}
	}
	return b
}

// timerSoonToneWAV is a short pre-warning ten seconds before a timer ends.
func timerSoonToneWAV() []byte {
	notes := []alarmNote{{0, 180, 880}, {220, 180, 880}, {440, 260, 660}}
	return toneFromNotes(notes)
}

// timerToneWAV is a distinct, bright arpeggio for a finished timer.
func timerToneWAV() []byte {
	notes := []alarmNote{{0, 180, 1046}, {200, 180, 1318}, {400, 180, 1046}, {600, 180, 1318}, {800, 350, 1568}, {1180, 350, 1318}, {1580, 300, 1568}}
	return toneFromNotes(notes)
}

func toneFromNotes(notes []alarmNote) []byte {
	const rate = 16000
	const frames = rate * 2
	b := make([]byte, 44+2*frames)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], rate)
	binary.LittleEndian.PutUint32(b[28:], rate*2)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], frames*2)
	for _, n := range notes {
		start := n.start * (rate / 1000)
		length := n.length * (rate / 1000)
		for i := 0; i < length && start+i < frames; i++ {
			envelope := min(1.0, float64(i)/240, float64(length-1-i)/480)
			sample := int16(math.Sin(float64(i)*2*math.Pi*float64(n.hz)/rate) * envelope * 13000)
			binary.LittleEndian.PutUint16(b[44+2*(start+i):], uint16(sample))
		}
	}
	return b
}

func (c *client) currentAlarmTone() string {
	if v := c.alarmTone.Load(); v != nil {
		return *v
	}
	if validAlarmTone(c.cfg.AlarmTone) {
		return c.cfg.AlarmTone
	}
	return "default"
}
func (c *client) loadAlarmTone() {
	p := filepath.Join(c.cfg.StateDir, "alarm-tone")
	f, e := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 32 {
		return
	}
	b, e := bounded(f, 32)
	v := strings.TrimSpace(string(b))
	if e == nil && v != "" && validAlarmTone(v) {
		c.alarmTone.Store(&v)
	}
}
func (c *client) updateAlarmTone(v string) {
	if v == "" || !validAlarmTone(v) || c.currentAlarmTone() == v {
		return
	}
	c.alarmTone.Store(&v)
	_ = atomicWrite(filepath.Join(c.cfg.StateDir, "alarm-tone"), []byte(v+"\n"))
}
