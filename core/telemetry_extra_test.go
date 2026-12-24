package main

import (
	"encoding/json"
	"testing"
)

func TestExtraMetricsWire(t *testing.T) {
	for _, tc := range []struct {
		k, v string
		ok   bool
	}{
		{"clock_offset_ms", "-35", true}, {"heartbeat_rtt_ms", "-1", false}, {"volume_pct", "0", true}, {"volume_pct", "101", false}, {"volume_pct", "null", false}, {"process_cpu_ticks", "18446744073709551615", true}, {"process_cpu_ticks", "18446744073709551616", false}, {"load1_milli", "1000001", false}, {"unknown", "3", false}} {
		var m deviceExtraMetrics
		if m.acceptExtra(tc.k, json.RawMessage(tc.v)) != tc.ok {
			t.Fatal(tc)
		}
	}
}
