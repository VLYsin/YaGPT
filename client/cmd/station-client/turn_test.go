package main

import (
	"net/http"
	"testing"
)

func TestTurnActionValidation(t *testing.T) {
	h := http.Header{}
	h.Set("X-YaGPT-Intent", "device_action")
	h.Set("X-YaGPT-Device-Operation", "volume_up")
	h.Set("X-YaGPT-Device-Value", "10")
	a, e := parseLocalAction(h, true)
	if e != nil || a == nil || *a.Value != 10 {
		t.Fatal(a, e)
	}
	if _, e = parseLocalAction(h, false); e == nil {
		t.Fatal("preview executed")
	}
	h.Set("X-YaGPT-Device-Value", "999")
	if _, e = parseLocalAction(h, true); e == nil {
		t.Fatal("invalid value")
	}
	h.Set("X-YaGPT-Device-Operation", "ssh")
	if _, e = parseLocalAction(h, true); e == nil {
		t.Fatal("unexpected action")
	}
}
