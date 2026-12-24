package main

import (
	"bytes"
	"encoding/json"
)

type deviceExtraMetrics struct {
	ProcessTicks *uint64 `json:"process_cpu_ticks,omitempty"`
	Load1Milli   *uint64 `json:"load1_milli,omitempty"`
	RTTMS        *int64  `json:"heartbeat_rtt_ms,omitempty"`
	OffsetMS     *int64  `json:"clock_offset_ms,omitempty"`
	VolumePct    *uint64 `json:"volume_pct,omitempty"`
}

func (m *deviceExtraMetrics) acceptExtra(k string, raw json.RawMessage) bool {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return false
	}
	switch k {
	case "process_cpu_ticks", "load1_milli", "volume_pct":
		var v uint64
		if json.Unmarshal(raw, &v) != nil {
			return false
		}
		switch k {
		case "process_cpu_ticks":
			m.ProcessTicks = &v
		case "load1_milli":
			if v > 1000000 {
				return false
			}
			m.Load1Milli = &v
		case "volume_pct":
			if v > 100 {
				return false
			}
			m.VolumePct = &v
		}
	case "heartbeat_rtt_ms", "clock_offset_ms":
		var v int64
		if json.Unmarshal(raw, &v) != nil {
			return false
		}
		if k == "heartbeat_rtt_ms" {
			if v < 0 || v > 10000 {
				return false
			}
			m.RTTMS = &v
		} else {
			if v < -86400000 || v > 86400000 {
				return false
			}
			m.OffsetMS = &v
		}
	default:
		return false
	}
	return true
}
