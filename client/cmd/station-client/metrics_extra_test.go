package main

import (
	"strings"
	"testing"
	"time"
)

func TestExtraMetricsFixture(t *testing.T) {
	c := new(stationMetricCache)
	n := time.Unix(1000, 0)
	read := func(p string) string {
		switch p {
		case "/proc/self/stat":
			return "55 (helper) (with spaces)) S 1 2 3 4 5 6 7 8 9 10 101 7"
		case "/proc/loadavg":
			return "0.53 1.03 1.06 3/582 182"
		}
		t.Fatal(p)
		return ""
	}
	c.heartbeat(n, n.Add(40*time.Millisecond), n.Add(-10*time.Millisecond))
	c.mixerReadback(0, n)
	m := c.collect(read, n.Add(time.Second))
	if m.ProcessTicks == nil || *m.ProcessTicks != 108 || m.Load1Milli == nil || *m.Load1Milli != 530 || m.RTTMS == nil || *m.RTTMS != 40 || m.OffsetMS == nil || *m.OffsetMS != -30 || m.VolumePct == nil || *m.VolumePct != 0 {
		t.Fatal(m)
	}
	m = c.collect(func(string) string { return strings.Repeat("x", 8193) }, n.Add(3*time.Minute))
	if m != (stationExtraMetrics{}) {
		t.Fatal(m)
	}
}
