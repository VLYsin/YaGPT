package main

import (
	"testing"
	"time"
)

func TestClockSyncNeeded(t *testing.T) {
	now := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	if _, ok := clockSyncNeeded(time.Time{}, now); ok {
		t.Fatal("zero server time")
	}
	if unix, ok := clockSyncNeeded(now.Add(30*time.Second), now); ok || unix != 0 {
		t.Fatal("small offset should not step")
	}
	if unix, ok := clockSyncNeeded(now.Add(10*time.Minute), now); !ok || unix != now.Add(10*time.Minute).Unix() {
		t.Fatal("large offset should step")
	}
	if unix, ok := clockSyncNeeded(now, time.Unix(0, 0)); !ok || unix != now.Unix() {
		t.Fatal("1970 clock should step")
	}
}
