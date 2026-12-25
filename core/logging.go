package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

// Configurable log levels. The level is set at startup by YAGPT_LOG_LEVEL and
// can be overridden by state/logging.json (saved from the Web UI: /v1/logging).
type logLevel int32

const (
	levelDebug logLevel = iota
	levelInfo
	levelWarn
	levelError
)

var (
	currentLogLevel atomic.Int32
	logLevels       = []string{"debug", "info", "warn", "error"}
)

func init() { currentLogLevel.Store(int32(levelInfo)) }

func logLevelName(l logLevel) string {
	if int(l) < 0 || int(l) >= len(logLevels) {
		return "info"
	}
	return logLevels[l]
}

func parseLogLevel(s string) (logLevel, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return levelDebug, true
	case "info":
		return levelInfo, true
	case "warn", "warning":
		return levelWarn, true
	case "error":
		return levelError, true
	}
	return levelInfo, false
}

func loggingPath() string { return filepath.Join(dataDir, "logging.json") }

// initLogLevel applies YAGPT_LOG_LEVEL first, then the saved state file.
func initLogLevel() {
	if v := strings.TrimSpace(os.Getenv("YAGPT_LOG_LEVEL")); v != "" {
		if l, ok := parseLogLevel(v); ok {
			currentLogLevel.Store(int32(l))
		}
	}
	b, e := readLocalState(loggingPath(), 256, 0600)
	if e == nil {
		var cfg struct {
			Level string `json:"level"`
		}
		if json.Unmarshal(b, &cfg) == nil {
			if l, ok := parseLogLevel(cfg.Level); ok {
				currentLogLevel.Store(int32(l))
			}
		}
	}
}

func logAt(l logLevel, format string, args ...any) {
	if int32(l) < currentLogLevel.Load() {
		return
	}
	log.Printf("["+logLevelName(l)+"] "+format, args...)
}

func logDebugf(format string, args ...any) { logAt(levelDebug, format, args...) }
func logInfof(format string, args ...any)  { logAt(levelInfo, format, args...) }
func logWarnf(format string, args ...any)  { logAt(levelWarn, format, args...) }
func logErrorf(format string, args ...any) { logAt(levelError, format, args...) }

func (s *core) registerLogging(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/logging", s.protected(func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]any{"level": logLevelName(logLevel(currentLogLevel.Load())), "levels": logLevels, "file": "state/logging.json", "env": "YAGPT_LOG_LEVEL"})
	}))
	mux.HandleFunc("PUT /v1/logging", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Level string `json:"level"`
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
		d.DisallowUnknownFields()
		if d.Decode(&in) != nil || d.Decode(&struct{}{}) != io.EOF {
			fail(w, 400, "invalid_logging_payload", "Expected {\"level\":\"debug|info|warn|error\"}")
			return
		}
		l, ok := parseLogLevel(in.Level)
		if !ok {
			fail(w, 400, "invalid_log_level", "Level must be debug, info, warn or error")
			return
		}
		b, _ := json.Marshal(map[string]string{"level": logLevelName(l)})
		if e := os.MkdirAll(filepath.Dir(loggingPath()), 0700); e != nil {
			fail(w, 500, "logging_save_failed", "Cannot save logging level")
			return
		}
		tmp := loggingPath() + ".new"
		if e := os.WriteFile(tmp, append(b, '\n'), 0600); e != nil || os.Rename(tmp, loggingPath()) != nil {
			_ = os.Remove(tmp)
			fail(w, 500, "logging_save_failed", "Cannot save logging level")
			return
		}
		currentLogLevel.Store(int32(l))
		logInfof("logging level set to %s", logLevelName(l))
		respond(w, 200, map[string]any{"level": logLevelName(l), "levels": logLevels})
	}))
}
