package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestLocalMetricsFixture(t *testing.T) {
	vals := map[string]string{"/proc/self/status": "VmRSS:\t123 kB\n", "/proc/self/cgroup": "0::/", "cgroup.type": "domain", "memory.current": "0", "memory.peak": "18446744073709551616", "memory.max": "max", "memory.events": "oom 5\noom_kill 2", "cpu.max": "150000 100000"}
	data, _ := json.Marshal(localMetrics(func(p string) (string, error) { return vals[strings.TrimPrefix(p, "/sys/fs/cgroup/")], nil }))
	for _, want := range []string{`"rss_bytes":125952`, `"memory_current_bytes":0`, `"memory_max_bytes":"max"`, `"memory_peak_bytes":null`, `"oom_kill":2`, `"cpu_quota_us":150000`} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("missing %s", want)
		}
	}
	vals["/proc/self/cgroup"] = "0::/../private"
	vals["/proc/self/status"] = strings.Repeat("x", localMetricCap) + "VmRSS: 1 kB"
	data, _ = json.Marshal(localMetrics(func(p string) (string, error) {
		if !strings.HasPrefix(p, "/proc/self/") {
			t.Fatal("unexpected read")
		}
		return vals[p], nil
	}))
	if !strings.Contains(string(data), `"cgroup_v2":null`) || !strings.Contains(string(data), `"rss_bytes":null`) {
		t.Fatal("reported unavailable metrics")
	}
}
func TestLocalMetricsEndpoint(t *testing.T) {
	s := testCore(t)
	mux := http.NewServeMux()
	s.registerLocalMetrics(mux)
	for _, tc := range []struct {
		m, token string
		code     int
	}{{"GET", "", 401}, {"GET", "device", 401}, {"POST", s.token, 405}, {"GET", s.token, 200}} {
		r := httptest.NewRequest(tc.m, "/v1/metrics/local", nil)
		r.Header.Set("Authorization", "Bearer "+tc.token)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatal(w.Code)
		}
		if w.Code == 200 && (!json.Valid(w.Body.Bytes()) || strings.Contains(w.Body.String(), "/proc/") || w.Header().Get("Cache-Control") != "no-store") {
			t.Fatal("invalid metric response")
		}
	}
}
func TestLocalMetricsReadBound(t *testing.T) {
	f := t.TempDir() + "/sample"
	if e := os.WriteFile(f, []byte(strings.Repeat("a", localMetricCap+1)), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := localMetricRead(f); e == nil {
		t.Fatal("accepted oversized file")
	}
}
