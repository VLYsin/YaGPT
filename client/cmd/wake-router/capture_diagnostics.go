package main

import (
	"time"
	"yagpt-client/internal/wakediag"
)

// Return a per-request callback: only invoke for explicit requests, never ping or passive audio.
func captureStatus(dir, mode string) func(string) {
	start := time.Now()
	return func(result string) {
		elapsed := time.Since(start).Milliseconds()
		if elapsed > 300000 {
			elapsed = 300000
		}
		_ = wakediag.Write(dir, wakediag.Record{Mode: mode, Result: result, ElapsedMS: elapsed})
	}
}
