package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestStateReadersRejectSpecialAndOversize(t *testing.T) {
	stores := []struct {
		name, legacy string
		max          int
		read         func(string) error
	}{
		{"alarms", `[{"id":"old","label":"Wake","due_at":"2020-01-01T10:00:00Z"}]`, alarmFileLimit, func(p string) error { _, e := loadAlarms(p); return e }},
		{"notes", "[]", 512 << 10, func(p string) error { _, e := newNoteStore(p).load(); return e }},
		{"radio", "[]", 256 << 10, func(p string) error { _, e := (&radioStore{path: p}).read(); return e }},
		{"registry", `{"version":1,"devices":[]}`, 8192, func(p string) error { _, e := openDeviceRegistry(p, nil); return e }},
		{"location", `{"name":"Москва","latitude":55.8,"longitude":37.6}`, 2048, func(p string) error { _, e := (&weatherService{path: p}).readLocation(); return e }},
	}
	for _, s := range stores {
		t.Run(s.name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "state")
			valid := filepath.Join(dir, "valid")
			if e := os.WriteFile(valid, []byte(s.legacy), 0600); e != nil {
				t.Fatal(e)
			}
			if e := s.read(valid); e != nil {
				t.Fatalf("legacy: %v", e)
			}
			if e := os.Symlink(valid, p); e != nil {
				t.Fatal(e)
			}
			if e := s.read(p); e == nil {
				t.Fatal("symlink accepted")
			}
			if e := os.Remove(p); e != nil {
				t.Fatal(e)
			}
			if e := syscall.Mkfifo(p, 0600); e != nil {
				t.Fatal(e)
			}
			done := make(chan error, 1)
			go func() { done <- s.read(p) }()
			select {
			case e := <-done:
				if e == nil {
					t.Fatal("FIFO accepted")
				}
			case <-time.After(time.Second):
				t.Fatal("FIFO blocked")
			}
			if e := s.read(os.DevNull); e == nil {
				t.Fatal("device accepted")
			}
			if e := os.Remove(p); e != nil {
				t.Fatal(e)
			}
			if e := os.WriteFile(p, []byte(s.legacy+strings.Repeat(" ", s.max+1)), 0600); e != nil {
				t.Fatal(e)
			}
			if e := s.read(p); e == nil {
				t.Fatal("oversize accepted")
			}
		})
	}
}
func TestForecastStartupIgnoresFIFO(t *testing.T) {
	p := filepath.Join(t.TempDir(), "loc")
	if e := os.WriteFile(p, []byte(`{"name":"A","latitude":0,"longitude":0}`), 0600); e != nil {
		t.Fatal(e)
	}
	if e := syscall.Mkfifo(p+".forecast", 0600); e != nil {
		t.Fatal(e)
	}
	done := make(chan *weatherService, 1)
	go func() { done <- newWeatherService(p) }()
	select {
	case v := <-done:
		if v.cached != nil {
			t.Fatal("unexpected forecast")
		}
	case <-time.After(time.Second):
		t.Fatal("forecast blocked startup")
	}
}
