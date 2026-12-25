package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestLoggingLevelAPI(t *testing.T) {
	oldDir := dataDir
	dataDir = t.TempDir()
	t.Cleanup(func() {
		dataDir = oldDir
		currentLogLevel.Store(int32(levelInfo))
	})
	currentLogLevel.Store(int32(levelInfo))
	c := testCore(t)
	w := call(c, "GET", "/v1/logging", "", false)
	if w.Code != 401 {
		t.Fatalf("without token: %d", w.Code)
	}
	w = call(c, "GET", "/v1/logging", "", true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"level":"info"`) || !strings.Contains(w.Body.String(), `"debug"`) {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	w = call(c, "PUT", "/v1/logging", `{"level":"debug"}`, true)
	if w.Code != 200 || logLevel(currentLogLevel.Load()) != levelDebug {
		t.Fatalf("put debug: %d %s level=%d", w.Code, w.Body.String(), currentLogLevel.Load())
	}
	b, e := os.ReadFile(loggingPath())
	if e != nil || !strings.Contains(string(b), `"debug"`) {
		t.Fatalf("state file: %v %q", e, b)
	}
	if st, e := os.Stat(loggingPath()); e != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("state permissions: %v %v", e, st)
	}
	for _, body := range []string{`{"level":"verbose"}`, `{"level":""}`, `{"level":"warn","extra":1}`, `bad`} {
		w = call(c, "PUT", "/v1/logging", body, true)
		if w.Code != 400 {
			t.Fatalf("bad body %q: %d", body, w.Code)
		}
	}
	// initLogLevel reads the saved level on restart.
	currentLogLevel.Store(int32(levelError))
	initLogLevel()
	if logLevel(currentLogLevel.Load()) != levelDebug {
		t.Fatalf("initLogLevel did not read state: %d", currentLogLevel.Load())
	}
	var out struct {
		Level string `json:"level"`
	}
	w = call(c, "GET", "/v1/logging", "", true)
	if json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Level != "debug" {
		t.Fatalf("level after init: %s", w.Body.String())
	}
}
