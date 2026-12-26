package main

import (
	"errors"
	"strings"
	"testing"
)

func TestProbeMuteFailureRollsBack(t *testing.T) {
	var calls []string
	run := func(args ...string) ([]byte, error) {
		key := strings.Join(args, " ")
		switch key {
		case "-f json list source-outputs":
			return []byte(`[{"index":1,"properties":{"application.process.id":"17","application.name":"Chromium"}},{"index":2,"properties":{"application.process.id":"17","application.name":"Chromium"}}]`), nil
		}
		calls = append(calls, key)
		if key == "set-source-output-mute 2 1" {
			return nil, errors.New("connection failed")
		}
		return nil, nil
	}
	muted := muteBrowserStreamsWith(run, map[int]bool{17: true})
	if muted != nil || strings.Join(calls, ";") != "set-source-output-mute 1 1;set-source-output-mute 2 1;set-source-output-mute 1 0" {
		t.Fatalf("isolation failure must abort and undo changes: muted=%v calls=%v", muted, calls)
	}
}
