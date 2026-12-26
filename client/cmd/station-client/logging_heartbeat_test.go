package main

import "testing"

func TestStationLogPrecedence(t *testing.T) {
	old := currentLogLevel.Load()
	t.Cleanup(func() { currentLogLevel.Store(old) })
	for _, tc := range []struct{ env, remote, local, want string }{
		{"", "debug", "warn", "debug"},
		{"", "", "warn", "warn"},
		{"error", "debug", "info", "error"},
		{"bad", "bad", "error", "error"},
		{"", "", "", "info"},
	} {
		t.Setenv("YAGPT_LOG_LEVEL", tc.env)
		applyLogLevel(tc.local, tc.remote)
		if got := logLevelName(logLevel(currentLogLevel.Load())); got != tc.want {
			t.Fatalf("got %s expected %s", got, tc.want)
		}
	}
}
