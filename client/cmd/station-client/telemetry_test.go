package main

import "testing"

func TestCollectStationTelemetry(t *testing.T) {
	data := map[string]string{"/proc/uptime": "123.42 5023.11", "/proc/self/status": "VmRSS:\t1234 kB\n", "/proc/meminfo": "MemAvailable: 9999 kB", micPath: "0\n", "/sys/class/gpio/gpio414/direction": "in", playbackPath: "state: PREPARED\n", "/proc/asound/card0/pcm0c/sub0/status": "state: RUNNING", "/proc/asound/card0/pcm1c/sub0/status": "state: RUNNING"}
	read := func(p string) string { return data[p] }
	v := collectStationTelemetry(read)
	if *v.Uptime != 123 || *v.RSS != 1234 || *v.Available != 9999 || !*v.Muted || !*v.Busy || !*v.Capture {
		t.Fatal(v)
	}
	delete(data, "/proc/asound/card0/pcm1c/sub0/status")
	data["/proc/uptime"] = "1.abc"
	data[playbackPath] = "garbage"
	data[micPath] = ""
	v = collectStationTelemetry(read)
	if v.Uptime != nil || v.Capture != nil || v.Busy != nil || v.Muted != nil {
		t.Fatal(v)
	}
	data["/proc/asound/card0/pcm0c/sub0/status"] = "closed"
	data[playbackPath] = "closed"
	v = collectStationTelemetry(read)
	if v.Capture == nil || *v.Capture || v.Busy == nil || *v.Busy {
		t.Fatal(v)
	}
}
