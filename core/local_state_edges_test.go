package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestQueueStoresRejectFIFO(t *testing.T) {
	for _, name := range []string{"jobs", "reminders"} {
		p := filepath.Join(t.TempDir(), name)
		if e := syscall.Mkfifo(p, 0600); e != nil {
			t.Fatal(e)
		}
		done := make(chan error, 1)
		go func() {
			if name == "jobs" {
				done <- newDeviceJobQueue(p).load()
			} else {
				done <- newReminderStore(p).load()
			}
		}()
		select {
		case e := <-done:
			if e == nil {
				t.Fatal("accepted FIFO")
			}
		case <-time.After(time.Second):
			t.Fatal("blocked on FIFO")
		}
	}
}
func TestCalendarUTCYearBoundary(t *testing.T) {
	s := &calendarStore{path: filepath.Join(t.TempDir(), "calendar.json")}
	z := time.FixedZone("MSK", 3*3600)
	old := calendarEvent{Title: "Legacy boundary", Start: time.Date(1970, 1, 1, 0, 15, 0, 0, z), End: time.Date(1970, 1, 1, 1, 15, 0, 0, z), Zone: "Europe/Moscow"}
	if _, e := s.add(old); e == nil {
		t.Fatal("new invalid UTC year accepted")
	}
	old.ID = "00112233445566778899aabbccddeeff"
	old.Start = old.Start.UTC()
	old.End = old.End.UTC()
	if e := s.save([]calendarEvent{old}); e != nil {
		t.Fatal(e)
	}
	if a, e := s.load(); e != nil || len(a) != 1 {
		t.Fatal("legacy item lost", e)
	}
	n := calendarEvent{Title: "Valid round trip", Start: time.Now().UTC().Add(time.Hour), End: time.Now().UTC().Add(2 * time.Hour), Zone: "UTC"}
	if _, e := s.add(n); e != nil {
		t.Fatal(e)
	}
	if a, e := s.load(); e != nil || len(a) != 2 {
		t.Fatal(e)
	}
}
func TestProviderConfigRejectsSymlink(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "p")
	if e := os.WriteFile(p, []byte("[]"), 0600); e != nil {
		t.Fatal(e)
	}
	l := filepath.Join(d, "link")
	if e := os.Symlink(p, l); e != nil {
		t.Fatal(e)
	}
	if _, e := loadProviders(l); e == nil {
		t.Fatal("accepted symlink")
	}
}
