package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"time"
)

type deviceAction struct {
	Type      string `json:"type"`
	Operation string `json:"operation"`
	Value     *int   `json:"value,omitempty"`
}
type deviceHardware interface {
	volume(context.Context) (int, error)
	setVolume(context.Context, int) error
	muted() bool
}
type alsaHardware struct{}

var volumePattern = regexp.MustCompile(`\[([0-9]{1,3})%\]`)

func parseVolume(b []byte) (int, error) {
	m := volumePattern.FindSubmatch(b)
	if len(m) != 2 {
		return 0, errors.New("mixer volume not found")
	}
	n, e := strconv.Atoi(string(m[1]))
	if e != nil || n < 0 || n > 100 {
		return 0, errors.New("invalid mixer value")
	}
	return n, nil
}
func (alsaHardware) volume(parent context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	b, e := exec.CommandContext(ctx, "/usr/bin/amixer", "get", "Master").Output()
	if e != nil {
		return 0, errors.New("mixer unavailable")
	}
	return parseVolume(b)
}
func (alsaHardware) setVolume(parent context.Context, n int) error {
	if n < 0 || n > 100 {
		return errors.New("volume must be 0..100")
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	if e := exec.CommandContext(ctx, "/usr/bin/amixer", "set", "Master", fmt.Sprintf("%d%%", n)).Run(); e != nil {
		return errors.New("mixer set failed")
	}
	return nil
}
func (alsaHardware) muted() bool { return !micEnabled() }
func executeLocalAction(ctx context.Context, h deviceHardware, a deviceAction) (string, error) {
	if a.Type != "device" {
		return "", errors.New("unsupported local action")
	}
	switch a.Operation {
	case "status":
		v, e := h.volume(ctx)
		if e != nil {
			return "", e
		}
		mic := "включён"
		if h.muted() {
			mic = "выключен"
		}
		return fmt.Sprintf("Громкость %d процентов. Микрофон %s.", v, mic), nil
	case "volume_get":
		v, e := h.volume(ctx)
		if e != nil {
			return "", e
		}
		return fmt.Sprintf("Громкость %d процентов.", v), nil
	case "volume_set", "volume_up", "volume_down":
		v := 10
		if a.Value != nil {
			v = *a.Value
		}
		if a.Operation == "volume_set" {
			if a.Value == nil || v < 0 || v > 100 {
				return "", errors.New("invalid volume value")
			}
		} else {
			if v < 1 || v > 20 {
				return "", errors.New("invalid relative volume")
			}
			old, e := h.volume(ctx)
			if e != nil {
				return "", e
			}
			if a.Operation == "volume_up" {
				v = old + v
			} else {
				v = old - v
			}
			if v < 0 {
				v = 0
			}
			if v > 100 {
				v = 100
			}
		}
		if e := h.setVolume(ctx, v); e != nil {
			return "", e
		}
		actual, e := h.volume(ctx)
		if e != nil {
			return "", e
		}
		return fmt.Sprintf("Громкость установлена на %d процентов.", actual), nil
	case "playback_stop", "playback_pause":
		return "Управление проигрывателем выполняется через локальный агент.", nil
	default:
		return "", errors.New("unsupported local operation")
	}
}
func (c *client) executeDeviceAction(ctx context.Context, a deviceAction) (string, error) {
	if a.Type != "device" {
		return "", errors.New("invalid action")
	}
	switch a.Operation {
	case "playback_stop", "playback_pause", "playback_resume", "playback_status":
		return controlOwnedPlayback(ctx, c.cfg.StateDir, a.Operation)
	default:
		return executeLocalAction(ctx, alsaHardware{}, a)
	}
}
