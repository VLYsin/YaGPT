package main

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"runtime"
	"runtime/metrics"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const localMetricCap = 16 * 1024

type localMetricReader func(string) (string, error)

func localMetricRead(name string) (string, error) {
	f, e := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return "", e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, localMetricCap+1))
	if len(b) > localMetricCap {
		return "", errors.New("oversize metric")
	}
	return string(b), e
}
func localMetricUint(s string) *uint64 {
	if len(s) == 0 || len(s) > 20 {
		return nil
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return nil
		}
	}
	v, e := strconv.ParseUint(s, 10, 64)
	if e != nil {
		return nil
	}
	return &v
}
func localMetricLimit(s string) any {
	if s == "max" {
		return "max"
	}
	return localMetricUint(s)
}
func localMetrics(read localMetricReader) map[string]any {
	get := func(p string) string {
		s, e := read(p)
		if e != nil || len(s) > localMetricCap {
			return ""
		}
		return strings.TrimSpace(s)
	}
	heap := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(heap)
	proc := map[string]any{"rss_bytes": nil, "cpu_user_us": nil, "cpu_system_us": nil}
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) == nil {
		proc["cpu_user_us"] = ru.Utime.Nano() / 1000
		proc["cpu_system_us"] = ru.Stime.Nano() / 1000
	}
	for _, line := range strings.Split(get("/proc/self/status"), "\n") {
		f := strings.Fields(line)
		if len(f) == 3 && f[0] == "VmRSS:" && f[2] == "kB" {
			if n := localMetricUint(f[1]); n != nil && *n <= ^uint64(0)/1024 {
				proc["rss_bytes"] = *n * 1024
			}
			break
		}
	}
	var cg map[string]any
	for _, line := range strings.Split(get("/proc/self/cgroup"), "\n") {
		rel, ok := strings.CutPrefix(line, "0::")
		if !ok || len(rel) > 1024 || !strings.HasPrefix(rel, "/") || path.Clean(rel) != rel {
			continue
		}
		base := path.Join("/sys/fs/cgroup", rel) + "/"
		if get(base+"cgroup.type") == "" && get(base+"cgroup.controllers") == "" {
			break
		}
		cg = map[string]any{"memory_current_bytes": localMetricUint(get(base + "memory.current")), "memory_peak_bytes": localMetricUint(get(base + "memory.peak")), "memory_max_bytes": localMetricLimit(get(base + "memory.max")), "oom": nil, "oom_kill": nil, "cpu_quota_us": nil, "cpu_period_us": nil}
		for _, l := range strings.Split(get(base+"memory.events"), "\n") {
			f := strings.Fields(l)
			if len(f) == 2 && (f[0] == "oom" || f[0] == "oom_kill") {
				cg[f[0]] = localMetricUint(f[1])
			}
		}
		if f := strings.Fields(get(base + "cpu.max")); len(f) == 2 {
			p := localMetricUint(f[1])
			q := localMetricUint(f[0])
			if p != nil && *p > 0 && (f[0] == "max" || (q != nil && *q > 0)) {
				cg["cpu_quota_us"] = localMetricLimit(f[0])
				cg["cpu_period_us"] = p
			}
		}
		break
	}
	return map[string]any{"sampled_at": time.Now().UTC(), "go": map[string]any{"heap_objects_bytes": heap[0].Value.Uint64(), "goroutines": runtime.NumGoroutine()}, "process": proc, "cgroup_v2": cg}
}
func (s *core) registerLocalMetrics(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/metrics/local", s.protected(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		respond(w, 200, localMetrics(localMetricRead))
	}))
}
