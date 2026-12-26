package main

import (
	"log"
	"os"
	"strings"
	"sync/atomic"
)

// Configurable station log levels: config.json "log_level" or YAGPT_LOG_LEVEL
// (env wins). Default is info; debug adds per-request wake/turn details.
type logLevel int32

const (
	levelDebug logLevel = iota
	levelInfo
	levelWarn
	levelError
)

var currentLogLevel atomic.Int32
var logLevels = []string{"debug", "info", "warn", "error"}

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

func setLogLevel(s string) bool {
	if l, ok := parseLogLevel(s); ok {
		currentLogLevel.Store(int32(l))
		return true
	}
	return false
}

func initLogLevelFromConfig(cfgLevel string) { applyLogLevel(cfgLevel, "") }

// Only an authenticated heartbeat may override the local default, never the
// operator's environment. An empty override restores the startup configuration.
func applyLogLevel(local, remote string) {
	if setLogLevel(os.Getenv("YAGPT_LOG_LEVEL")) || setLogLevel(remote) || setLogLevel(local) {
		return
	}
	currentLogLevel.Store(int32(levelInfo))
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
