package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	logSettingsMu   sync.Mutex
	stationLogLevel string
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
	logSettingsMu.Lock()
	defer logSettingsMu.Unlock()
	stationLogLevel = ""
	currentLogLevel.Store(int32(levelInfo))
	if v := strings.TrimSpace(os.Getenv("YAGPT_LOG_LEVEL")); v != "" {
		if l, ok := parseLogLevel(v); ok {
			currentLogLevel.Store(int32(l))
		}
	}
	b, e := readLocalState(loggingPath(), 256, 0600)
	if e == nil {
		var cfg struct {
			Level        string `json:"level"`
			StationLevel string `json:"station_level"`
		}
		if json.Unmarshal(b, &cfg) == nil {
			if l, ok := parseLogLevel(cfg.StationLevel); ok {
				stationLogLevel = logLevelName(l)
			}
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

func configuredStationLogLevel() string {
	logSettingsMu.Lock()
	defer logSettingsMu.Unlock()
	return stationLogLevel
}

// Old clients that only send "level" leave the station override unchanged.
func saveLogLevels(level logLevel, station *string) (string, error) {
	logSettingsMu.Lock()
	defer logSettingsMu.Unlock()
	next := stationLogLevel
	if station != nil {
		next = *station
	}
	b, err := json.Marshal(map[string]string{"level": logLevelName(level), "station_level": next})
	if err != nil {
		return "", err
	}
	if err = savePrivateConfig(loggingPath(), append(b, '\n')); err != nil {
		return "", err
	}
	stationLogLevel = next
	currentLogLevel.Store(int32(level))
	return next, nil
}

func (s *core) registerLogging(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/logging", s.protected(func(w http.ResponseWriter, r *http.Request) {
		logSettingsMu.Lock()
		level, station := logLevelName(logLevel(currentLogLevel.Load())), stationLogLevel
		logSettingsMu.Unlock()
		respond(w, 200, map[string]any{"level": level, "station_level": station, "levels": logLevels, "file": "state/logging.json", "env": "YAGPT_LOG_LEVEL"})
	}))
	mux.HandleFunc("PUT /v1/logging", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Level        string  `json:"level"`
			StationLevel *string `json:"station_level"`
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
		d.DisallowUnknownFields()
		if d.Decode(&in) != nil || d.Decode(&struct{}{}) != io.EOF {
			fail(w, 400, "invalid_logging_payload", "Expected a level and optional station_level")
			return
		}
		l, ok := parseLogLevel(in.Level)
		if !ok {
			fail(w, 400, "invalid_log_level", "Level must be debug, info, warn or error")
			return
		}
		if in.StationLevel != nil && *in.StationLevel != "" {
			v, ok := parseLogLevel(*in.StationLevel)
			if !ok {
				fail(w, 400, "invalid_station_log_level", "Station level must be empty, debug, info, warn or error")
				return
			}
			*in.StationLevel = logLevelName(v)
		}
		station, err := saveLogLevels(l, in.StationLevel)
		if err != nil {
			fail(w, 500, "logging_save_failed", "Cannot save logging level")
			return
		}
		logInfof("logging level set to %s", logLevelName(l))
		respond(w, 200, map[string]any{"level": logLevelName(l), "station_level": station, "levels": logLevels})
	}))
}
