package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMicrophoneMuteOverridesReadiness(t *testing.T) {
	for _, op := range []string{"listen", "dialog", "listen_cancel"} {
		t.Run(op, func(t *testing.T) {
			c := testCore(t)
			c.device = &deviceGateway{cfg: deviceConfig{ID: "mini", Token: strings.Repeat("b", 64), Provider: "mock"}}
			c.jobQueue = newDeviceJobQueue(filepath.Join(t.TempDir(), "jobs.json"))
			now := time.Now()
			c.device.lastSeen.Store(now.UnixNano())
			yes := true
			c.device.telemetryStore.sample.Store(&deviceTelemetry{
				LastChecked: now, Muted: &yes, JobsReady: &yes, ExplicitReady: &yes, DialogReady: &yes,
			})
			w := call(c, "POST", "/v1/device/jobs", `{"operation":"`+op+`","ttl_seconds":10}`, true)
			if op == "listen_cancel" {
				if w.Code != 201 || len(c.jobQueue.rows) != 1 || c.jobQueue.rows[0].Operation != "listen_cancel" {
					t.Fatalf("cancel blocked: %d", w.Code)
				}
			} else if w.Code != 409 || !strings.Contains(w.Body.String(), "listen_unavailable") || len(c.jobQueue.rows) != 0 {
				t.Fatalf("mute not enforced before queuing: http=%d queued=%d", w.Code, len(c.jobQueue.rows))
			}
		})
	}
}
