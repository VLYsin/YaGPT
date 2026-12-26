package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

type scheduledAlarm struct {
	ID                     string `json:"id"`
	DueAt                  string `json:"due_at"`
	Kind                   string `json:"kind"`
	Acknowledged           bool   `json:"acknowledged"`
	Played                 bool   `json:"played"`
	Paused                 bool   `json:"paused,omitempty"`
	PausedRemainingSeconds int64  `json:"paused_remaining_seconds,omitempty"`
}

var errAlarmSnoozed = errors.New("alarm snoozed")

const (
	alarmMaxDuration    = 10 * time.Minute
	alarmRampDuration   = 30 * time.Second
	alarmSnoozeDuration = 5 * time.Minute
)

type alarmCache struct {
	Alarms []scheduledAlarm `json:"alarms"`
}

func loadCache(path string) alarmCache {
	f, e := os.Open(path)
	if e != nil {
		return alarmCache{}
	}
	defer f.Close()
	b, e := bounded(f, 1<<20)
	var a alarmCache
	if e != nil || json.Unmarshal(b, &a) != nil || len(a.Alarms) > 1000 {
		return alarmCache{}
	}
	return a
}
func saveCache(path string, a alarmCache) error {
	b, e := json.Marshal(a)
	if e != nil {
		return e
	}
	old, _ := os.ReadFile(path)
	if !bytes.Equal(old, b) {
		if e := atomicWrite(path, b); e != nil {
			return e
		}
	}
	dir, e := os.Open(filepath.Dir(path))
	if e != nil {
		return e
	}
	defer dir.Close()
	return dir.Sync()
}
func mergeCache(old alarmCache, next []scheduledAlarm) alarmCache {
	played := map[occurrence]bool{}
	for _, a := range old.Alarms {
		if a.Played {
			played[a.key()] = true
		}
	}
	out := alarmCache{Alarms: []scheduledAlarm{}}
	seen := map[occurrence]bool{}
	for _, a := range next {
		k := a.key()
		if seen[k] || a.ID == "" {
			continue
		}
		seen[k] = true
		if !a.Acknowledged {
			a.Played = played[a.key()]
			out.Alarms = append(out.Alarms, a)
		}
	}
	return out
}

type occurrence struct{ id, due string }

func (a scheduledAlarm) key() occurrence { return occurrence{a.ID, a.DueAt} }

const alarmGrace = 30 * time.Minute

func (c *client) ackAlarm(ctx context.Context, a scheduledAlarm) error {
	q := url.Values{"due_at": {a.DueAt}}
	return c.json(ctx, "POST", "/alarms/"+url.PathEscape(a.ID)+"/ack?"+q.Encode(), nil, nil)
}

func (c *client) snoozeAlarm(ctx context.Context, a scheduledAlarm) error {
	body := map[string]any{"seconds": int(alarmSnoozeDuration.Seconds()), "due_at": a.DueAt}
	return c.json(ctx, "POST", "/alarms/"+url.PathEscape(a.ID)+"/snooze", body, nil)
}

func (c *client) pauseAlarm(ctx context.Context, a scheduledAlarm) error {
	return c.json(ctx, "POST", "/alarms/"+url.PathEscape(a.ID)+"/pause", nil, nil)
}

func (c *client) resumeAlarm(ctx context.Context, a scheduledAlarm) error {
	return c.json(ctx, "POST", "/alarms/"+url.PathEscape(a.ID)+"/resume", nil, nil)
}

// runAlarm owns the speaker until the occurrence is stopped, snoozed or times
// out after ten minutes. The melody repeats and volume ramps from 0 to the
// configured category level (alarm or timer).
func (c *client) runAlarm(ctx context.Context, a scheduledAlarm) error {
	_, _ = controlOwnedPlayback(ctx, c.cfg.StateDir, "playback_stop")
	unlock, e := audioLock(c.cfg.StateDir)
	if e != nil {
		logWarnf("alarm: audio lock failed: kind=%s id=%s err=%v", a.Kind, a.ID, e)
		return e
	}
	defer unlock()
	logInfof("alarm start: kind=%s id=%s due=%s", a.Kind, a.ID, a.DueAt)
	cmdPath := filepath.Join(c.cfg.StateDir, "alarm-command")
	_ = os.Remove(cmdPath)
	defer os.Remove(cmdPath)
	marker := filepath.Join(c.cfg.StateDir, "alarm-active")
	_ = os.WriteFile(marker, []byte("1\n"), 0600)
	defer os.Remove(marker)
	var tone []byte
	var target int
	if a.Kind == "timer" {
		tone = timerToneWAV()
		target = categoryVolume(c.cfg.StateDir, "timer")
	} else {
		tone = alarmToneWAV(c.currentAlarmTone())
		target = categoryVolume(c.cfg.StateDir, "alarm")
	}
	deadline := time.Now().Add(alarmMaxDuration)
	start := time.Now()
	for ctx.Err() == nil && time.Now().Before(deadline) {
		if b, er := os.ReadFile(cmdPath); er == nil {
			cmd := strings.TrimSpace(string(b))
			_ = os.Remove(cmdPath)
			switch cmd {
			case "stop":
				logInfof("alarm stop requested: kind=%s id=%s", a.Kind, a.ID)
				_ = c.ackAlarm(context.Background(), a)
				return nil
			case "snooze":
				logInfof("alarm snooze requested: kind=%s id=%s", a.Kind, a.ID)
				if er := c.snoozeAlarm(context.Background(), a); er == nil {
					return errAlarmSnoozed
				}
			}
		}
		pct := target
		if a.Kind != "timer" {
			if elapsed := time.Since(start); elapsed < alarmRampDuration && alarmRampDuration > 0 {
				pct = int(float64(target) * elapsed.Seconds() / alarmRampDuration.Seconds())
			}
		}
		if pct < 0 {
			pct = 0
		}
		pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		e := playAtVolume(pctx, tone, pct)
		cancel()
		if e != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			logErrorf("alarm play failed: kind=%s id=%s err=%v", a.Kind, a.ID, e)
			return e
		}
	}
	logInfof("alarm finished: kind=%s id=%s", a.Kind, a.ID)
	_ = c.ackAlarm(context.Background(), a)
	return nil
}

type alarmIO struct {
	now             func() time.Time
	fetch           func(context.Context) ([]scheduledAlarm, error)
	ack, play, warn func(context.Context, scheduledAlarm) error
	snooze          func(context.Context, scheduledAlarm) error
	remove          func(context.Context, scheduledAlarm) error
	pause           func(context.Context, scheduledAlarm) error
	resume          func(context.Context, scheduledAlarm) error
	save            func(alarmCache) error
	commandPath     string
	retry           time.Duration
}

func (c *client) alarmIO(path string) alarmIO {
	return alarmIO{now: time.Now, retry: time.Second,
		fetch: func(ctx context.Context) ([]scheduledAlarm, error) {
			var alarms []scheduledAlarm
			e := c.json(ctx, "GET", "/alarms", nil, &alarms)
			if len(alarms) > 1000 {
				return nil, errors.New("alarm snapshot exceeds limit")
			}
			return alarms, e
		},
		ack: func(ctx context.Context, a scheduledAlarm) error {
			return c.ackAlarm(ctx, a)
		},
		play: func(ctx context.Context, a scheduledAlarm) error {
			return c.runAlarm(ctx, a)
		},
		warn: func(ctx context.Context, a scheduledAlarm) error {
			_, _ = controlOwnedPlayback(ctx, c.cfg.StateDir, "playback_stop")
			unlock, e := audioLock(c.cfg.StateDir)
			if e != nil {
				return e
			}
			defer unlock()
			return playAtVolume(ctx, timerSoonToneWAV(), categoryVolume(c.cfg.StateDir, "timer"))
		},
		snooze: func(ctx context.Context, a scheduledAlarm) error { return c.snoozeAlarm(ctx, a) },
		remove: func(ctx context.Context, a scheduledAlarm) error {
			return c.json(ctx, "DELETE", "/alarms/"+url.PathEscape(a.ID), nil, nil)
		},
		pause:       func(ctx context.Context, a scheduledAlarm) error { return c.pauseAlarm(ctx, a) },
		resume:      func(ctx context.Context, a scheduledAlarm) error { return c.resumeAlarm(ctx, a) },
		commandPath: filepath.Join(c.cfg.StateDir, "alarm-command"),
		save:        func(cache alarmCache) error { return saveCache(path, cache) }}
}

type alarmResult struct {
	kind     string
	key      occurrence
	snapshot []scheduledAlarm
	err      error
}

// A paused timer is not a candidate for another pause, and a running
// timer must not shadow a paused timer when the user asks to resume it.
func timerTarget(cache alarmCache, cmd string) (scheduledAlarm, bool) {
	var target scheduledAlarm
	found := false
	for _, a := range cache.Alarms {
		if a.Kind != "timer" || a.Acknowledged || a.Played {
			continue
		}
		if cmd == "resume" && !a.Paused || (cmd == "pause" || cmd == "snooze") && a.Paused {
			continue
		}
		if !found || a.DueAt < target.DueAt {
			target, found = a, true
		}
	}
	return target, found
}

// Cached deadlines and network operations do not share a blocking loop. This
// goroutine alone owns cache, retries, and in-flight occurrence identities.
func scheduleAlarms(parent context.Context, cache alarmCache, interval time.Duration, io alarmIO) {
	ctx, cancel := context.WithCancel(parent)
	var workers sync.WaitGroup

	results := make(chan alarmResult, 3)
	start := func(kind string, a scheduledAlarm, timeout time.Duration, op func(context.Context) ([]scheduledAlarm, error)) context.CancelFunc {
		c, stop := context.WithTimeout(ctx, timeout)
		workers.Add(1)
		go func() {
			defer workers.Done()
			defer stop()
			rows, e := op(c)
			results <- alarmResult{kind, a.key(), rows, e}
		}()
		return stop
	}
	var nextFetch, nextSave time.Time
	var fetching, playing, acking, warning, dirty bool
	var startup = true
	var activeOccurrence occurrence
	var stopActive context.CancelFunc
	recordPlayback := func(k occurrence) {
		for i, a := range cache.Alarms {
			if a.key() == k {
				cache.Alarms[i].Played = true
				dirty = true
				return
			}
		}
	}
	defer func() {
		cancel()
		workers.Wait()
		close(results)
		for r := range results {
			if r.kind == "play" && r.err == nil {
				recordPlayback(r.key)
			}
		}
		if dirty {
			if e := io.save(cache); e != nil {
				logWarnf("alarm cache was not saved during shutdown")
			}
		}
	}()
	playRetry := map[occurrence]time.Time{}
	ackRetry := map[occurrence]time.Time{}
	acked := map[occurrence]bool{}
	warned := map[occurrence]bool{}
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	poll := time.NewTicker(500 * time.Millisecond)
	defer poll.Stop()
	for ctx.Err() == nil {
		now := io.now()
		if !playing && io.commandPath != "" {
			if b, e := os.ReadFile(io.commandPath); e == nil {
				cmd := strings.TrimSpace(string(b))
				_ = os.Remove(io.commandPath)
				target, found := timerTarget(cache, cmd)
				if found {
					var e error
					switch cmd {
					case "stop":
						e = io.remove(ctx, target)
					case "pause", "snooze":
						if !target.Paused {
							e = io.pause(ctx, target)
						}
					case "resume":
						if target.Paused {
							e = io.resume(ctx, target)
						}
					}
					if e == nil {
						nextFetch = now
					}
				}
			}
		}
		if !fetching && !nextFetch.After(now) {
			fetching = true
			start("fetch", scheduledAlarm{}, 2*time.Second, io.fetch)
		}
		if dirty && !nextSave.After(now) {
			if e := io.save(cache); e == nil {
				dirty = false
			} else {
				nextSave = now.Add(io.retry)
			}
		}
		var wake time.Time
		consider := func(t time.Time) {
			if wake.IsZero() || t.Before(wake) {
				wake = t
			}
		}
		if !fetching {
			consider(nextFetch)
		}
		if dirty {
			consider(nextSave)
		}
		for _, a := range cache.Alarms {
			if a.Acknowledged {
				continue
			}
			if a.Paused {
				continue
			}
			k := a.key()
			due, e := time.Parse(time.RFC3339Nano, a.DueAt)
			if e != nil {
				continue
			}
			if a.Played {
				if acking || acked[k] || dirty {
					continue
				}
				if t := ackRetry[k]; t.After(now) {
					consider(t)
					continue
				}
				acking = true
				start("ack", a, 2*time.Second, func(c context.Context) ([]scheduledAlarm, error) { return nil, io.ack(c, a) })
			} else {
				if startup && a.Kind == "timer" && !due.After(now) {
					if !acking && !acked[k] {
						acking = true
						start("ack", a, 2*time.Second, func(c context.Context) ([]scheduledAlarm, error) { return nil, io.ack(c, a) })
					}
					continue
				}
				if a.Kind == "timer" && !warned[k] && !warning && !playing {
					warnAt := due.Add(-10 * time.Second)
					if warnAt.After(now) {
						consider(warnAt)
					} else if due.After(now) {
						warning = true
						start("warn", a, 5*time.Second, func(c context.Context) ([]scheduledAlarm, error) { return nil, io.warn(c, a) })
					}
				}
				if playing || now.Sub(due) > alarmGrace {
					if !playing && !a.Played && !acked[k] && !ackRetry[k].After(now) {
						logWarnf("alarm skipped (late): kind=%s id=%s due=%s", a.Kind, a.ID, a.DueAt)
					}
					continue
				}
				if t := playRetry[k]; t.After(due) {
					due = t
				}
				if due.After(now) {
					consider(due)
					continue
				}
				logInfof("alarm due: kind=%s id=%s due=%s", a.Kind, a.ID, a.DueAt)
				playing = true
				activeOccurrence = k
				stopActive = start("play", a, alarmMaxDuration+time.Minute, func(c context.Context) ([]scheduledAlarm, error) { return nil, io.play(c, a) })
			}
		}
		var tick <-chan time.Time
		if !wake.IsZero() {
			timer.Reset(wake.Sub(io.now()))
			tick = timer.C
		}
		select {
		case <-ctx.Done():
			return
		case <-tick:
		case <-poll.C:
		case r := <-results:
			now = io.now()
			switch r.kind {
			case "fetch":
				fetching = false
				nextFetch = now.Add(interval)
				if r.err == nil {
					startup = false
					next := mergeCache(cache, r.snapshot)
					if !slices.Equal(cache.Alarms, next.Alarms) {
						cache = next
						dirty = true
					}
					live := map[occurrence]bool{}
					for _, a := range cache.Alarms {
						live[a.key()] = true
					}
					if playing && !live[activeOccurrence] {
						stopActive()
					}
					for k := range playRetry {
						if !live[k] {
							delete(playRetry, k)
						}
					}
					for k := range ackRetry {
						if !live[k] {
							delete(ackRetry, k)
						}
					}
					for k := range acked {
						if !live[k] {
							delete(acked, k)
						}
					}
					for k := range warned {
						if !live[k] {
							delete(warned, k)
						}
					}
				}
			case "play":
				playing = false
				if errors.Is(r.err, errAlarmSnoozed) {
					logInfof("alarm snoozed: id=%s", r.key.id)
					nextFetch = now
				} else if r.err != nil {
					logWarnf("alarm play error: id=%s err=%v", r.key.id, r.err)
					playRetry[r.key] = now.Add(io.retry)
				} else {
					logInfof("alarm played: id=%s due=%s", r.key.id, r.key.due)
					recordPlayback(r.key)
				}
			case "warn":
				warning = false
				if r.err == nil {
					warned[r.key] = true
				}
			case "ack":
				acking = false
				if r.err == nil {
					acked[r.key] = true
					nextFetch = now
				} else {
					ackRetry[r.key] = now.Add(interval)
				}
			}
		}
		timer.Stop()
	}
}

// Only one process may advance a device's occurrence journal at a time.
func alarmOwner(dir string) (func(), error) {
	f, e := os.OpenFile(filepath.Join(dir, "alarms-owner.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		f.Close()
		return nil, errors.New("alarm scheduler is already running or cannot obtain its lock")
	}
	return func() { _ = f.Close() }, nil
}
func serve(ctx context.Context, c *client, args []string) error {
	f := flag.NewFlagSet("serve", flag.ContinueOnError)
	alarms := f.Bool("alarms", false, "enable local alarm playback")
	standaloneLighting := f.Bool("standalone-lighting", false, "apply staged lighting only while native Quasar is stopped")
	interval := f.Duration("interval", 10*time.Second, "heartbeat interval")
	if e := f.Parse(args); e != nil {
		return e
	}
	if *interval < 3*time.Second || *interval > 30*time.Second {
		return errors.New("interval must be 3–30 sec")
	}
	if e := os.MkdirAll(c.cfg.StateDir, 0700); e != nil {
		return e
	}
	ensureMuteGPIO()
	clock := newStationClock()
	go clock.run(ctx, c.cfg.StateDir)
	go wakeLoop(ctx, c)
	go buttonLoop(ctx, c)
	path := filepath.Join(c.cfg.StateDir, "alarms-cache.json")
	if *alarms {
		release, e := alarmOwner(c.cfg.StateDir)
		if e != nil {
			return e
		}
		defer release()
		child, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); scheduleAlarms(child, loadCache(path), *interval, c.alarmIO(path)) }()
		defer func() { stop(); <-done }()
	}
	jobsCtx, jobsStop := context.WithCancel(ctx)
	jobsDone := make(chan struct{})
	go func() {
		defer close(jobsDone)
		backoff := 5 * time.Second
		for jobsCtx.Err() == nil {
			if e := runJobs(jobsCtx, c); e == nil || jobsCtx.Err() != nil {
				return
			}
			logWarnf("device job runner unavailable; retrying safely")
			t := time.NewTimer(backoff)
			select {
			case <-jobsCtx.Done():
				t.Stop()
				return
			case <-t.C:
			}
			if backoff < 30*time.Second {
				backoff *= 2
				if backoff > 30*time.Second {
					backoff = 30 * time.Second
				}
			}
		}
	}()
	defer func() { jobsStop(); <-jobsDone }()
	var spotifyPoll spotifyProfilePoll
	var lightingPoll lightingProfilePoll
	profileCtx, profileStop := context.WithCancel(ctx)
	defer func() { profileStop(); spotifyPoll.wg.Wait(); lightingPoll.wg.Wait() }()
	connected := false
	initialized := false
	ticker := time.NewTicker(*interval)
	defer ticker.Stop()
	for {
		child, cancel := context.WithTimeout(ctx, 5*time.Second)
		h, e := c.statusWithTelemetry(child)
		cancel()
		ok := e == nil
		if ok {
			applyLogLevel(c.cfg.LogLevel, h.LogLevel)
			clock.setZone(h.Timezone)
			syncClockFromServer(h.ServerTime)
		}
		spotifyPoll.heartbeat(profileCtx, c, time.Now(), ok)
		lightingPoll.heartbeat(profileCtx, c, time.Now(), ok, *standaloneLighting, h.Timezone)
		if ok != connected || !initialized {
			if ok {
				logInfof("station connected")
			} else {
				logWarnf("station offline; retrying")
			}
			initialized = true
			connected = ok
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
