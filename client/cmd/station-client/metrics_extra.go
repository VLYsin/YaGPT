package main

import (
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
)

type stationExtraMetrics struct {
	ProcessTicks *uint64 `json:"process_cpu_ticks,omitempty"`
	Load1Milli   *uint64 `json:"load1_milli,omitempty"`
	RTTMS        *int64  `json:"heartbeat_rtt_ms,omitempty"`
	OffsetMS     *int64  `json:"clock_offset_ms,omitempty"`
	VolumePct    *uint64 `json:"volume_pct,omitempty"`
}
type stationMetricCache struct {
	mu          sync.Mutex
	at, volAt   time.Time
	rtt, offset int64
	vol         uint64
}

// Only cache successful authenticated heartbeats, never adjust the system clock.
func (c *stationMetricCache) heartbeat(start, end, server time.Time) {
	d := end.Sub(start)
	if d < 0 || d > 10*time.Second || server.IsZero() {
		return
	}
	offset := server.Sub(start.Add(d / 2)).Milliseconds()
	if offset < -86400000 || offset > 86400000 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at.After(end) {
		return
	}
	c.at = end
	c.rtt = d.Milliseconds()
	c.offset = offset
}

// Call only upon an actual mixer readback, not when requesting a new volume.
func (c *stationMetricCache) mixerReadback(pct uint64, at time.Time) {
	if pct > 100 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.volAt.After(at) {
		return
	}
	c.volAt = at
	c.vol = pct
}
func (c *stationMetricCache) collect(read func(string) string, now time.Time) stationExtraMetrics {
	var m stationExtraMetrics
	if s := read("/proc/self/stat"); len(s) <= 8192 {
		// comm can contain spaces and closing parentheses. State is field 3.
		if i := strings.LastIndexByte(s, ')'); i >= 0 {
			f := strings.Fields(s[i+1:])
			if len(f) >= 13 {
				u, e := strconv.ParseUint(f[11], 10, 64)
				v, ee := strconv.ParseUint(f[12], 10, 64)
				if e == nil && ee == nil && u <= math.MaxUint64-v {
					total := u + v
					m.ProcessTicks = &total
				}
			}
		}
	}
	if s := read("/proc/loadavg"); len(s) <= 8192 {
		f := strings.Fields(s)
		if len(f) > 0 && len(f[0]) <= 10 {
			w, p, ok := strings.Cut(f[0], ".")
			if ok && len(p) > 0 && len(p) <= 3 {
				a, e := strconv.ParseUint(w, 10, 32)
				b, ee := strconv.ParseUint(p+strings.Repeat("0", 3-len(p)), 10, 16)
				if e == nil && ee == nil && a*1000+b <= 1000000 {
					n := a*1000 + b
					m.Load1Milli = &n
				}
			}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	fresh := func(t time.Time) bool { return !t.IsZero() && !now.Before(t) && now.Sub(t) <= 2*time.Minute }
	if fresh(c.at) {
		r, o := c.rtt, c.offset
		m.RTTMS = &r
		m.OffsetMS = &o
	}
	if fresh(c.volAt) {
		v := c.vol
		m.VolumePct = &v
	}
	return m
}
