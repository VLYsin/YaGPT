package main

import (
	"sync/atomic"
	"time"
)

// The legacy Core rejects unknown telemetry keys. Wait for a capability
// acknowledgement before sending even the bounded, non-textual wake codes.
type wakeMonitor struct {
	enabled atomic.Bool
	state   atomic.Value // string
	last    atomic.Pointer[wakeEvent]
}

type wakeEvent struct {
	code string
	at   time.Time
}

func (m *wakeMonitor) listener(state string) {
	if m.state.Load() != state {
		m.state.Store(state)
	}
}

func (m *wakeMonitor) event(code string) {
	m.last.Store(&wakeEvent{code, time.Now()})
}

func (m *wakeMonitor) report(t *stationTelemetry, now time.Time) {
	if !m.enabled.Load() {
		return
	}
	t.WakeListener, _ = m.state.Load().(string)
	if v := m.last.Load(); v != nil && now.Sub(v.at) >= 0 && now.Sub(v.at) < 5*time.Minute {
		t.WakeEvent = v.code
	}
}
