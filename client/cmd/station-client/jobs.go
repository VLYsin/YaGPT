package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

type stationJob struct {
	ID           string    `json:"id"`
	DeviceID     string    `json:"device_id"`
	Operation    string    `json:"operation"`
	Value        *int      `json:"value"`
	Text         string    `json:"text"`
	Created      time.Time `json:"created_at"`
	RadioID      string    `json:"radio_id"`
	MediaID      string    `json:"media_id"`
	SoundCloudID string    `json:"soundcloud_id"`
	YouTubeID    string    `json:"youtube_id"`
	VolumeTarget string    `json:"volume_target"`
	Tone         string    `json:"tone"`
	Status       string    `json:"status"`
	Expires      time.Time `json:"expires_at"`
}
type stationJobAck struct {
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}
type jobReceipt struct {
	Ack     stationJobAck `json:"ack"`
	Expires time.Time     `json:"expires_at"`
	Settled bool          `json:"settled,omitempty"`
}
type jobRunner struct {
	c           *client
	parent      context.Context
	onlineSince time.Time
	nextPoll    time.Duration
	legacyUntil time.Time
	trigger     func(context.Context, string) error
	path        string
	p           *ownedPlayer
	receipts    map[string]jobReceipt
	execute     func(context.Context, stationJob) (string, error)
}

func newJobRunner(ctx context.Context, c *client) (*jobRunner, error) {
	r := &jobRunner{c: c, parent: ctx, path: filepath.Join(c.cfg.StateDir, "job-receipts.json"), p: newOwnedPlayer(c.cfg.StateDir), receipts: map[string]jobReceipt{}}
	r.trigger = func(ctx context.Context, action string) error {
		return exec.CommandContext(ctx, "/data/opt/etc/yagpt-client/wake-experimental/yagpt-wake-router", "--trigger", action).Run()
	}
	r.execute = r.perform
	f, e := os.Open(r.path)
	if os.IsNotExist(e) {
		return r, nil
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	raw, e := bounded(f, 128<<10)
	if e != nil {
		return nil, e
	}
	if json.Unmarshal(raw, &r.receipts) != nil || r.receipts == nil || len(r.receipts) > 256 {
		return nil, errors.New("invalid job receipt journal")
	}
	return r, nil
}
func (r *jobRunner) save() error {
	b, e := json.Marshal(r.receipts)
	if e != nil {
		return e
	}
	if e = atomicWrite(r.path, b); e != nil {
		return e
	}
	d, e := os.Open(filepath.Dir(r.path))
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}

// An announcement may override its own volume without changing later replies.
func sayVolume(stateDir string, override *int) (int, error) {
	if override == nil {
		return categoryVolume(stateDir, "speech"), nil
	}
	if *override < 0 || *override > 100 {
		return 0, errors.New("invalid announcement volume")
	}
	return *override, nil
}

func (r *jobRunner) perform(ctx context.Context, j stationJob) (string, error) {
	switch j.Operation {
	case "status", "volume_get", "volume_set", "volume_up", "volume_down":
		if (j.Operation == "volume_up" || j.Operation == "volume_down") && j.Value != nil && *j.Value < 5 {
			return "", errors.New("invalid volume")
		}
		if j.VolumeTarget != "" {
			msg, value, e := updateCategoryVolume(r.c.cfg.StateDir, j.Operation, j.VolumeTarget, j.Value)
			if e == nil && j.Operation != "volume_get" {
				showDisplayVolume(value)
			}
			return msg, e
		}
		msg, e := executeLocalAction(ctx, alsaHardware{}, deviceAction{Type: "device", Operation: j.Operation, Value: j.Value})
		if e == nil {
			if vol, err := (alsaHardware{}).volume(ctx); err == nil {
				r.c.metrics.mixerReadback(uint64(vol), time.Now())
				if j.Operation != "status" && j.Operation != "volume_get" {
					showDisplayVolume(vol)
				}
			}
		}
		return msg, e
	case "alarm_tone_set":
		if !validAlarmTone(j.Tone) || j.Tone == "" || j.Tone == "default" {
			return "", errors.New("invalid alarm tone")
		}
		r.c.updateAlarmTone(j.Tone)
		return "Звук будильника изменён.", nil
	case "alarm_stop", "alarm_snooze", "alarm_resume":
		cmd := "stop"
		if j.Operation == "alarm_snooze" {
			cmd = "snooze"
		} else if j.Operation == "alarm_resume" {
			cmd = "resume"
		}
		if e := atomicWrite(filepath.Join(r.c.cfg.StateDir, "alarm-command"), []byte(cmd+"\n")); e != nil {
			return "", e
		}
		return "Команда будильнику передана.", nil
	case "listen", "listen_cancel", "dialog":
		action := "cancel"
		if j.Operation == "listen" || j.Operation == "dialog" {
			now := time.Now()
			if r.onlineSince.IsZero() || j.Created.Before(r.onlineSince) || now.Before(j.Created) || now.Sub(j.Created) > 5*time.Second || !j.Expires.After(now) || j.Expires.Sub(j.Created) > 10*time.Second {
				return "", errors.New("stale listen request")
			}
			action = j.Operation
		}
		session := ""
		if action == "dialog" {
			var grant struct {
				ID   string `json:"id"`
				Mode string `json:"mode"`
			}
			if err := r.c.json(ctx, "POST", "/dialog-sessions", map[string]string{"job_id": j.ID}, &grant); err != nil {
				return "", err
			}
			if grant.ID != "" && opaqueJobID.MatchString(grant.ID) && grant.Mode == "" {
				session = grant.ID
				action = "dialog:" + session
			} else if grant.ID != "" || grant.Mode != "stateless" {
				return "", errors.New("invalid dialogue grant")
			}
		}
		if err := r.trigger(ctx, action); err != nil {
			if session != "" {
				cleanup, stop := context.WithTimeout(r.parent, 2*time.Second)
				_ = r.c.json(cleanup, "DELETE", "/dialog-sessions/"+session, nil, nil)
				stop()
			}
			return "", err
		}
		if j.Operation == "dialog" {
			return "Явный диалог запущен (до двух реплик).", nil
		}
		if action == "listen" {
			return "Команда прослушивания принята.", nil
		}
		return "Отмена принята.", nil
	case "say":
		if n := utf8.RuneCountInString(j.Text); n < 1 || n > 300 || strings.TrimSpace(j.Text) == "" || strings.IndexFunc(j.Text, unicode.IsControl) >= 0 {
			return "", errors.New("invalid phrase")
		}
		volume, e := sayVolume(r.c.cfg.StateDir, j.Value)
		if e != nil {
			return "", e
		}
		// Voice replies may interrupt our own music, but never Quasar/Alice.
		r.p.preempt(ctx, focusPriorityVoice)
		if !audioIdle() {
			return "", errPlayerBusy
		}
		wave, e := r.c.tts(ctx, j.Text)
		if e != nil {
			return "", e
		}
		unlock, e := audioLock(r.c.cfg.StateDir)
		if e != nil {
			return "", errPlayerBusy
		}
		defer unlock()
		if !audioIdle() {
			return "", errPlayerBusy
		}
		if e = playSpeechAtVolume(ctx, wave, volume); e != nil {
			return "", e
		}
		return "Фраза произнесена.", nil
	case "radio_play":
		if !audioIdle() {
			return "", errPlayerBusy
		}
		meta, err := r.c.fetchRadio(ctx, j.RadioID)
		if err != nil {
			return "", err
		}
		if err = ctx.Err(); err != nil {
			return "", err
		}
		if err = r.p.loadRadio(r.parent, meta); err != nil {
			return "", err
		}
		return "Поток радио открыт, декодер запущен.", nil
	case "soundcloud_play":
		if !soundCloudIDOK(j.SoundCloudID) {
			return "", errors.New("invalid SoundCloud track")
		}
		if !audioIdle() {
			return "", errPlayerBusy
		}
		var meta stationStream
		if e := r.c.json(ctx, "GET", "/soundcloud/"+j.SoundCloudID, nil, &meta); e != nil {
			return "", e
		}
		if meta.ID != j.SoundCloudID {
			return "", errors.New("SoundCloud track mismatch")
		}
		if _, e := stationStreamOrigin(meta.URL); e != nil {
			return "", e
		}
		if e := ctx.Err(); e != nil {
			return "", e
		}
		if e := r.p.loadStream(r.parent, meta); e != nil {
			return "", e
		}
		return "Поток SoundCloud открыт, декодер запущен.", nil
	case "youtube_play":
		if !youtubeIDOK(j.YouTubeID) {
			return "", errors.New("invalid YouTube track")
		}
		if !audioIdle() {
			return "", errPlayerBusy
		}
		var meta stationStream
		if e := r.c.json(ctx, "GET", "/youtube/"+j.YouTubeID, nil, &meta); e != nil {
			return "", e
		}
		if meta.ID != j.YouTubeID || meta.Mime != "audio/mp4" {
			return "", errors.New("YouTube track mismatch")
		}
		if _, e := stationStreamOrigin(meta.URL); e != nil {
			return "", e
		}
		if e := ctx.Err(); e != nil {
			return "", e
		}
		id := j.YouTubeID
		meta.Refresh = func(c context.Context) (stationStream, error) {
			var fresh stationStream
			if e := r.c.json(c, "GET", "/youtube/"+id+"?refresh=1", nil, &fresh); e != nil {
				return stationStream{}, e
			}
			if fresh.ID != id || fresh.Mime != "audio/mp4" {
				return stationStream{}, errors.New("YouTube track mismatch")
			}
			if _, e := stationStreamOrigin(fresh.URL); e != nil {
				return stationStream{}, e
			}
			return fresh, nil
		}
		if e := r.p.loadStream(r.parent, meta); e != nil {
			return "", e
		}
		return "Поток YouTube открыт, декодер запущен.", nil
	case "media_play":
		if !audioIdle() {
			return "", errPlayerBusy
		}
		f, e := r.c.fetchMedia(ctx, j.MediaID)
		if e != nil {
			return "", e
		}
		if e = ctx.Err(); e != nil {
			f.Close()
			return "", e
		}
		if e = r.p.loadJob(r.parent, f, j.ID, j.MediaID); e != nil {
			return "", e
		}
		return "Воспроизведение начато.", nil
	case "playback_pause", "playback_stop", "playback_resume":
		return r.p.control(r.parent, j.Operation)
	default:
		return "", errors.New("unsupported job")
	}
}
func (r *jobRunner) ack(ctx context.Context, id string, rec jobReceipt) error {
	e := r.c.json(ctx, "POST", "/jobs/"+id+"/ack", rec.Ack, nil)
	var a apiFailure
	if e != nil && !(errors.As(e, &a) && (a.status == 404 || a.status == 409 || a.status == 410)) {
		return e
	}
	if rec.Ack.Status == "busy" {
		delete(r.receipts, id)
	} else {
		rec.Settled = true
		r.receipts[id] = rec
	}
	return r.save()
}
func (r *jobRunner) makeRoom() bool {
	if len(r.receipts) < 256 {
		return true
	}
	oldest := ""
	var expires time.Time
	for id, rec := range r.receipts {
		if rec.Settled && (oldest == "" || rec.Expires.Before(expires)) {
			oldest = id
			expires = rec.Expires
		}
	}
	if oldest == "" {
		return false
	}
	delete(r.receipts, oldest)
	return true
}
func (r *jobRunner) step(ctx context.Context) (err error) {
	defer func() {
		if err != nil {
			r.onlineSince = time.Time{}
		}
	}()
	now := time.Now()
	changed := false
	for id, rec := range r.receipts {
		if !opaqueJobID.MatchString(id) {
			return errors.New("invalid journal ID")
		}
		if !now.Before(rec.Expires) {
			delete(r.receipts, id)
			changed = true
			continue
		}
		if !rec.Settled {
			if e := r.ack(ctx, id, rec); e != nil {
				return e
			}
		}
	}
	if changed {
		if e := r.save(); e != nil {
			return e
		}
	}
	// Playback may have finished between polls. Report it before blocking on GET.
	_ = r.p.flushPlaybackReceipts(ctx, r.c)
	start := time.Now()
	first := r.onlineSince.IsZero()
	long := !first && !start.Before(r.legacyUntil)
	path := "/jobs"
	if long {
		path += "?wait_ms=10000"
	}
	poll, stop := context.WithTimeout(ctx, 13*time.Second)
	raw, _, e := r.c.request(poll, "GET", path, "", nil, 96<<10)
	stop()
	var failure apiFailure
	if long && errors.As(e, &failure) && (failure.status == 400 || failure.status == 404) {
		r.legacyUntil = time.Now().Add(10 * time.Minute)
	}
	if e != nil {
		return e
	}
	var batch struct {
		Jobs []stationJob `json:"jobs"`
	}
	if json.Unmarshal(raw, &batch) != nil || len(batch.Jobs) > 128 {
		return errors.New("invalid job batch")
	}
	sortJobsByPriority(batch.Jobs)
	if r.onlineSince.IsZero() {
		r.onlineSince = start
	}
	// An older server may simply ignore wait_ms. Never spin on an empty
	// immediate response or a batch of duplicate/unusable jobs.
	r.nextPoll = 3 * time.Second
	if first || (long && time.Since(start) >= time.Second) {
		r.nextPoll = 100 * time.Millisecond
	}
	seen := map[string]bool{}
	for _, j := range batch.Jobs {
		if len(seen) >= 8 {
			break
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		if !opaqueJobID.MatchString(j.ID) || j.DeviceID != r.c.cfg.ID || j.Status != "queued" || !time.Now().Before(j.Expires) || time.Until(j.Expires) > 61*time.Minute || seen[j.ID] {
			continue
		}
		seen[j.ID] = true
		if _, ok := r.receipts[j.ID]; ok {
			continue
		}
		r.nextPoll = 100 * time.Millisecond
		if !r.makeRoom() {
			return errors.New("unsettled receipt capacity exhausted")
		}
		// At-most-once physical effects: if power fails after this write, never replay.
		rec := jobReceipt{Ack: stationJobAck{"failed", "Выполнение прервано; результат неизвестен."}, Expires: j.Expires}
		r.receipts[j.ID] = rec
		if e := r.save(); e != nil {
			return e
		}
		child, cancel := context.WithDeadline(ctx, j.Expires)
		message, e := r.execute(child, j)
		cancel()
		if e == nil {
			rec.Ack = stationJobAck{"completed", message}
		} else if errors.Is(e, errPlayerBusy) {
			rec.Ack = stationJobAck{"busy", "Звук занят."}
		} else {
			rec.Ack = stationJobAck{"failed", "Не удалось выполнить команду на станции."}
		}
		r.receipts[j.ID] = rec
		if e := r.save(); e != nil {
			return e
		}
		if e := r.ack(ctx, j.ID, rec); e != nil {
			return e
		}
	}
	_ = r.p.flushPlaybackReceipts(ctx, r.c)
	return nil
}

const ownedControlName = "owned-media.sock"

func validControl(s string) bool {
	switch s {
	case "playback_stop", "playback_pause", "playback_resume", "playback_status":
		return true
	}
	return false
}
func safeControlDir(dir string) error {
	st, e := os.Lstat(dir)
	if e != nil {
		return e
	}
	who, ok := st.Sys().(*syscall.Stat_t)
	if !st.IsDir() || st.Mode().Perm()&0077 != 0 || !ok || who.Uid != uint32(os.Geteuid()) {
		return errors.New("unsafe media control directory")
	}
	return nil
}
func ownedControlListener(ctx context.Context, dir string, p *ownedPlayer) (func(), error) {
	if e := safeControlDir(dir); e != nil {
		return nil, e
	}
	path := filepath.Join(dir, ownedControlName)
	if st, e := os.Lstat(path); e == nil {
		who, ok := st.Sys().(*syscall.Stat_t)
		if st.Mode()&os.ModeSocket == 0 || !ok || who.Uid != uint32(os.Geteuid()) {
			return nil, errors.New("unexpected control socket path")
		}
		if e = os.Remove(path); e != nil {
			return nil, e
		}
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	l, e := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if e != nil {
		return nil, e
	}
	if e = os.Chmod(path, 0600); e != nil {
		l.Close()
		return nil, e
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, e := l.AcceptUnix()
			if e != nil {
				return
			}
			func() {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(2 * time.Second))
				buf, e := bounded(conn, 32)
				if e != nil {
					return
				}
				op := string(buf)
				if !validControl(op) {
					_ = json.NewEncoder(conn).Encode(stationJobAck{"failed", "Недопустимая команда."})
					return
				}
				msg, e := p.control(ctx, op)
				if e != nil {
					_ = json.NewEncoder(conn).Encode(stationJobAck{"failed", "Нет доступного проигрывания YaGPT или звук занят."})
					return
				}
				_ = json.NewEncoder(conn).Encode(stationJobAck{"completed", msg})
			}()
		}
	}()
	return func() { l.Close(); <-done }, nil
}

// Cross-process local CLI entry point. Uses only this user's private socket.
func controlOwnedPlayback(ctx context.Context, dir, op string) (string, error) {
	if !validControl(op) {
		return "", errors.New("invalid playback operation")
	}
	if e := safeControlDir(dir); e != nil {
		return "", e
	}
	path := filepath.Join(dir, ownedControlName)
	st, e := os.Lstat(path)
	if e != nil {
		return "", e
	}
	who, ok := st.Sys().(*syscall.Stat_t)
	if !ok || who.Uid != uint32(os.Geteuid()) || st.Mode()&os.ModeSocket == 0 || st.Mode().Perm() != 0600 {
		return "", errors.New("unsafe media socket")
	}
	d := net.Dialer{Timeout: time.Second}
	conn, e := d.DialContext(ctx, "unix", path)
	if e != nil {
		return "", e
	}
	defer conn.Close()
	t := time.Now().Add(4 * time.Second)
	if dl, ok := ctx.Deadline(); ok && dl.Before(t) {
		t = dl
	}
	conn.SetDeadline(t)
	if _, e = io.Copy(conn, bytes.NewBufferString(op)); e != nil {
		return "", e
	}
	if e = conn.(*net.UnixConn).CloseWrite(); e != nil {
		return "", e
	}
	raw, e := bounded(conn, 1024)
	if e != nil {
		return "", e
	}
	var ack stationJobAck
	if json.Unmarshal(raw, &ack) != nil || ack.Status != "completed" {
		return "", errors.New("нет доступного проигрывания YaGPT или звук занят")
	}
	return ack.Message, nil
}
func runJobs(ctx context.Context, c *client) error {
	if e := os.MkdirAll(c.cfg.StateDir, 0700); e != nil {
		return e
	}
	owner, e := os.OpenFile(filepath.Join(c.cfg.StateDir, "jobs-owner.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return e
	}
	defer owner.Close()
	if e = syscall.Flock(int(owner.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return e
	}
	r, e := newJobRunner(ctx, c)
	if e != nil {
		return e
	}
	defer r.p.control(ctx, "playback_stop")
	shutdown, e := ownedControlListener(ctx, c.cfg.StateDir, r.p)
	if e != nil {
		return e
	}
	defer shutdown()
	c.jobsReady.Store(true)
	defer c.jobsReady.Store(false)
	pause := 3 * time.Second
	for ctx.Err() == nil {
		e = r.step(ctx)
		delay := r.nextPoll
		if e != nil {
			if pause < 30*time.Second {
				pause *= 2
			}
			if pause > 30*time.Second {
				pause = 30 * time.Second
			}
			delay = pause
		} else {
			pause = 3 * time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
	return nil
}
