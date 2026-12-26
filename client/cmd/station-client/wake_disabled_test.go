package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWakeDisabledConfig(t *testing.T) {
	old := currentLogLevel.Load()
	defer currentLogLevel.Store(old)
	dir := t.TempDir()
	path := filepath.Join(dir, "client.json")
	for _, tc := range []struct{ name, extra, want string }{
		{"disabled-server", `,"disable_wake":true`, "disabled"},
		{"disabled-even-with-model", `,"disable_wake":true,"local_wake_model":"/missing/model.tflite"`, "disabled"},
		{"legacy-local", `,"local_wake_model":"/missing/model.tflite"`, "model_error"},
		{"legacy-server", "", ""},
		{"invalid-boolean", `,"disable_wake":"yes"`, "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := fmt.Sprintf(`{"server":"https://fixture.invalid","id":"mini","token":"%s","certificate":"test","state_dir":%q%s}`, strings.Repeat("a", 64), dir, tc.extra)
			if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			conf, err := loadConfig(path)
			if tc.want == "invalid" {
				if err == nil {
					t.Fatal("invalid flag accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			c := &client{cfg: conf}
			// Never enter a live capture loop, even if a future regression
			// drops the off switch. A missing model must not be loaded in off mode.
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			wakeLoop(ctx, c)
			var sample stationTelemetry
			c.wake.report(&sample, time.Now())
			if sample.WakeListener != "" {
				t.Fatal("reported before capability was negotiated")
			}
			c.wake.enabled.Store(true)
			c.wake.report(&sample, time.Now())
			if sample.WakeListener != tc.want {
				t.Fatalf("listener=%q want=%q", sample.WakeListener, tc.want)
			}
		})
	}
}
