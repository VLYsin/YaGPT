package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"
)

const clientVersion = "0.9.0"
const defaultConfig = "/data/opt/etc/yagpt-client/config.json"
const maxInput = 700000
const maxOutput = 8 << 20
const micPath = "/sys/class/gpio/gpio414/value"
const playbackPath = "/proc/asound/card0/pcm0p/sub0/status"

type config struct {
	Server         string `json:"server"`
	ID             string `json:"id"`
	Token          string `json:"token"`
	Certificate    string `json:"certificate"`
	StateDir       string `json:"state_dir"`
	AlarmTone      string `json:"alarm_tone,omitempty"`
	LogLevel       string `json:"log_level,omitempty"`
	DisableWake    bool   `json:"disable_wake,omitempty"`
	LocalWakeModel string `json:"local_wake_model,omitempty"`
}
type client struct {
	wake      wakeMonitor
	jobsReady atomic.Bool
	metrics   stationMetricCache
	alarmTone atomic.Pointer[string]
	lighting  atomic.Pointer[lightingStatus]
	cfg       config
	http      *http.Client
	base      string
}
type heartbeat struct {
	ID              string    `json:"id"`
	Version         string    `json:"version"`
	Provider        string    `json:"provider"`
	Timezone        string    `json:"timezone"`
	Status          string    `json:"status"`
	ServerTime      time.Time `json:"server_time"`
	AlarmTone       string    `json:"alarm_tone,omitempty"`
	LogLevel        string    `json:"log_level,omitempty"`
	WakeDiagnostics bool      `json:"wake_diagnostics,omitempty"`
}

func bounded(r io.Reader, n int64) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(r, n+1))
	if e != nil {
		return nil, e
	}
	if int64(len(b)) > n {
		return nil, errors.New("response exceeds limit")
	}
	return b, nil
}
func loadConfig(path string) (config, error) {
	var c config
	f, e := os.Open(path)
	if e != nil {
		return c, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 {
		return c, errors.New("config permissions must be 0600")
	}
	b, e := bounded(f, 8192)
	if e != nil {
		return c, e
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF || len(c.ID) < 1 || len(c.ID) > 64 || len(c.Token) != 64 || c.Certificate == "" || c.StateDir == "" || !validAlarmTone(c.AlarmTone) {
		return c, errors.New("invalid client config")
	}
	if _, e = hex.DecodeString(c.Token); e != nil {
		return c, errors.New("invalid device credential")
	}
	if c.LocalWakeModel != "" && (!filepath.IsAbs(c.LocalWakeModel) || strings.ContainsAny(c.LocalWakeModel, "\r\n\x00")) {
		return c, errors.New("local_wake_model must be an absolute path")
	}
	if c.LogLevel != "" {
		if _, ok := parseLogLevel(c.LogLevel); !ok {
			return c, errors.New("invalid log_level")
		}
	}
	initLogLevelFromConfig(c.LogLevel)
	return c, nil
}
func newClient(c config) (*client, error) {
	u, e := url.Parse(c.Server)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("server must be a dedicated HTTPS origin")
	}
	pem, e := os.ReadFile(c.Certificate)
	if e != nil || len(pem) > 65536 {
		return nil, errors.New("server certificate unavailable")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("invalid pinned certificate")
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}, MaxIdleConns: 2, MaxIdleConnsPerHost: 1, IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 95 * time.Second}
	cl := &client{cfg: c, http: &http.Client{Transport: tr, Timeout: 105 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, base: strings.TrimRight(c.Server, "/") + "/device/v1"}
	cl.loadAlarmTone()
	return cl, nil
}

type apiFailure struct {
	status int
	code   string
}

func (e apiFailure) Error() string { return fmt.Sprintf("server HTTP %d (%s)", e.status, e.code) }
func safeCode(s string) string {
	if s == "" || len(s) > 80 {
		return "unknown"
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
			return "unknown"
		}
	}
	return s
}
func (c *client) requestFull(ctx context.Context, method, path, ctype string, b []byte, limit int64) ([]byte, http.Header, error) {
	r, e := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(b))
	if e != nil {
		return nil, nil, e
	}
	r.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	r.Header.Set("X-Device-ID", c.cfg.ID)
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	res, e := c.http.Do(r)
	if e != nil {
		return nil, nil, errVoiceTransport
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		raw, _ := bounded(res.Body, 8192)
		var v struct{ Error struct{ Code string } }
		_ = json.Unmarshal(raw, &v)
		return nil, nil, apiFailure{res.StatusCode, safeCode(v.Error.Code)}
	}
	raw, e := bounded(res.Body, limit)
	return raw, res.Header.Clone(), e
}
func (c *client) request(ctx context.Context, method, path, ctype string, b []byte, limit int64) ([]byte, string, error) {
	raw, h, e := c.requestFull(ctx, method, path, ctype, b, limit)
	return raw, h.Get("Content-Type"), e
}

func (c *client) json(ctx context.Context, method, path string, in, out any) error {
	var b []byte
	if in != nil {
		b, _ = json.Marshal(in)
	}
	raw, _, e := c.request(ctx, method, path, "application/json", b, 1<<20)
	if e != nil {
		return e
	}
	if out != nil && json.Unmarshal(raw, out) != nil {
		return errors.New("invalid server response")
	}
	return nil
}
func (c *client) status(ctx context.Context) (heartbeat, error) {
	var h heartbeat
	e := c.json(ctx, "GET", "/heartbeat", nil, &h)
	if e == nil && (h.ID != c.cfg.ID || h.Status != "ready") {
		e = errors.New("invalid heartbeat")
	}
	return h, e
}
func micEnabled() bool {
	dir, e := os.ReadFile("/sys/class/gpio/gpio414/direction")
	if e != nil || strings.TrimSpace(string(dir)) != "in" {
		return false
	}
	b, e := os.ReadFile(micPath)
	return e == nil && strings.TrimSpace(string(b)) == "1"
}
func audioIdle() bool {
	b, e := os.ReadFile(playbackPath)
	return e == nil && strings.TrimSpace(string(b)) == "closed"
}
func muteGuard(parent context.Context, read func() bool) (context.Context, context.CancelFunc, error) {
	if !read() {
		return nil, nil, errors.New("hardware microphone is muted or unavailable")
	}
	ctx, cancel := context.WithCancel(parent)
	go func() {
		t := time.NewTicker(100 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if !read() {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, cancel, nil
}
func validWAV(b []byte, wantInput bool) bool {
	if len(b) < 44 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" || uint64(binary.LittleEndian.Uint32(b[4:8]))+8 != uint64(len(b)) {
		return false
	}
	fmtOK, dataOK := false, false
	off := 12
	for off+8 <= len(b) {
		n := int64(binary.LittleEndian.Uint32(b[off+4 : off+8]))
		start := off + 8
		if n > int64(len(b)-start) || n+n%2 > int64(len(b)-start) {
			return false
		}
		p := b[start : start+int(n)]
		switch string(b[off : off+4]) {
		case "fmt ":
			if fmtOK || len(p) < 16 {
				return false
			}
			rate := binary.LittleEndian.Uint32(p[4:8])
			if binary.LittleEndian.Uint16(p[:2]) != 1 || binary.LittleEndian.Uint16(p[2:4]) != 1 || binary.LittleEndian.Uint16(p[14:16]) != 16 || binary.LittleEndian.Uint16(p[12:14]) != 2 || binary.LittleEndian.Uint32(p[8:12]) != rate*2 || rate < 8000 || rate > 48000 || (wantInput && rate != 16000) {
				return false
			}
			fmtOK = true
		case "data":
			if dataOK || n < 3200 || n%2 != 0 || (wantInput && n > 640000) {
				return false
			}
			dataOK = true
		}
		off = start + int(n+n%2)
	}
	return off == len(b) && fmtOK && dataOK
}
func (c *client) stt(ctx context.Context, b []byte) (string, error) {
	if !validWAV(b, true) {
		return "", errors.New("expected PCM16 mono 16kHz WAV (max 20 sec)")
	}
	raw, _, e := c.request(ctx, "POST", "/stt", "audio/wav", b, 16384)
	if e != nil {
		return "", e
	}
	var out struct{ Text string }
	if json.Unmarshal(raw, &out) != nil || strings.TrimSpace(out.Text) == "" || len(out.Text) > 8192 {
		return "", errors.New("invalid speech recognition")
	}
	return out.Text, nil
}
func truncate(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}
func (c *client) tts(ctx context.Context, text string) ([]byte, error) {
	b, _ := json.Marshal(map[string]string{"text": truncate(text, 550)})
	raw, ct, e := c.request(ctx, "POST", "/tts", "application/json", b, maxOutput)
	if e != nil {
		return nil, e
	}
	if !strings.HasPrefix(ct, "audio/wav") || !validWAV(raw, false) {
		return nil, errors.New("invalid synthesized audio")
	}
	return raw, nil
}

type commandReply struct {
	Intent, Text string
	Executed     bool
	Action       *deviceAction
}

func (c *client) answer(ctx context.Context, text string, execute bool) (string, error) {
	if utf8.RuneCountInString(text) <= 300 {
		var cmd commandReply
		e := c.json(ctx, "POST", "/commands", map[string]any{"text": text, "execute": execute}, &cmd)
		if e != nil {
			return "", e
		}
		if cmd.Intent == "device_action" && cmd.Action != nil {
			if !execute {
				return cmd.Text, nil
			}
			return c.executeDeviceAction(ctx, *cmd.Action)
		}
		if cmd.Intent != "" && cmd.Intent != "unknown" {
			return cmd.Text, nil
		}
	}
	var reply struct{ Text string }
	if e := c.json(ctx, "POST", "/chat", map[string]string{"text": truncate(text, 2000)}, &reply); e != nil {
		return "", e
	}
	if reply.Text == "" {
		return "", errors.New("empty answer")
	}
	return reply.Text, nil
}
func atomicWrite(path string, b []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".tmp-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if e = f.Chmod(0600); e != nil {
		return e
	}
	if _, e = f.Write(b); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}
func play(ctx context.Context, b []byte) error {
	if !audioIdle() {
		return errors.New("native audio is busy")
	}
	f, e := os.CreateTemp("/tmp", "yagpt-play-*.wav")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	playCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(playCtx, "/usr/bin/aplay", "-q", "-D", "default", f.Name())
	return cmd.Run()
}

type phaseIndicator struct {
	dir, path string
	cancel    context.CancelFunc
	done      chan struct{}
}

func newIndicator() (*phaseIndicator, error) {
	dir, e := os.MkdirTemp("/tmp", "yagpt-phase-")
	if e != nil {
		return nil, e
	}
	return &phaseIndicator{dir: dir, path: filepath.Join(dir, "phase")}, nil
}
func (i *phaseIndicator) set(parent context.Context, phase string) {
	if i == nil {
		return
	}
	if i.cancel != nil {
		i.cancel()
		<-i.done
		i.cancel = nil
	}
	if atomicWrite(i.path, []byte(phase+"\n")) != nil {
		return
	}
	if phase == "IDLE" || phase == "MUTED" || parent.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	i.cancel = cancel
	i.done = make(chan struct{})
	go func() {
		defer close(i.done)
		cmd := exec.CommandContext(ctx, "/data/opt/bin/yagpt-station-display", "phase", i.path, phase)
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
		cmd.WaitDelay = time.Second
		_ = cmd.Run()
	}()
}
func (i *phaseIndicator) close() {
	if i == nil {
		return
	}
	i.set(context.Background(), "IDLE")
	os.RemoveAll(i.dir)
}
func record(ctx context.Context, seconds int) ([]byte, error) {
	if seconds < 1 || seconds > 20 {
		return nil, errors.New("recording duration must be 1-20 sec")
	}
	// Never steal capture from Quasar. A verified local wake/capture adapter may provide a WAV instead.
	for _, p := range []string{"/proc/asound/card0/pcm0c/sub0/status", "/proc/asound/card0/pcm1c/sub0/status"} {
		b, e := os.ReadFile(p)
		if e != nil || strings.TrimSpace(string(b)) != "closed" {
			return nil, errors.New("native Alice owns microphone capture; use the separate wake adapter or WAV file")
		}
	}
	f, e := os.CreateTemp("/tmp", "yagpt-record-*.wav")
	if e != nil {
		return nil, e
	}
	path := f.Name()
	f.Close()
	defer os.Remove(path)
	recordCtx, cancel := context.WithTimeout(ctx, time.Duration(seconds+3)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(recordCtx, "/usr/bin/arecord", "-q", "-D", "default", "-f", "S16_LE", "-r", "16000", "-c", "1", "-d", fmt.Sprint(seconds), path)
	if e = cmd.Run(); e != nil {
		return nil, errors.New("microphone recording failed")
	}
	f, e = os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	return bounded(f, maxInput)
}
func runTalk(parent context.Context, c *client, args []string) (result error) {
	f := flag.NewFlagSet("talk", flag.ContinueOnError)
	file := f.String("file", "", "WAV or - for stdin")
	rec := f.Bool("record", false, "explicit recording, only if native capture idle")
	pdm := f.Bool("standalone-pdm", false, "explicit Mini 2 raw PDM capture only when Quasar is stopped")
	seconds := f.Int("seconds", 5, "seconds")
	out := f.String("out", "", "optional WAV output")
	doPlay := f.Bool("play", false, "play reply locally")
	execute := f.Bool("execute", false, "execute recognized local timer/alarm commands")
	indicate := f.Bool("indicator", false, "show phase on clock")
	session := f.String("session-id", "", "explicit short dialogue session")
	if e := f.Parse(args); e != nil {
		return e
	}
	if *pdm && (!*rec || !*indicate || *seconds < 1 || *seconds > 10) {
		return errors.New("standalone PDM requires --record --indicator and 1-10 seconds")
	}
	if *session != "" && (!opaqueJobID.MatchString(*session) || *rec) {
		return errors.New("invalid explicit session")
	}
	if (*file == "") == (!*rec) || (*out == "" && !*doPlay) {
		return errors.New("choose --file or --record, and --out or --play")
	}
	unlock, e := audioLock(c.cfg.StateDir)
	if e != nil {
		return e
	}
	defer unlock()
	ctx, cancel, e := muteGuard(parent, micEnabled)
	if e != nil {
		return e
	}
	defer cancel()
	var i *phaseIndicator
	if *indicate {
		i, e = newIndicator()
		if e != nil {
			return e
		}
		defer i.close()
	}
	defer func() {
		if feedbackFor(result) != fbNone && ctx.Err() == nil && micEnabled() && *doPlay && *indicate {
			phase := "ERROR"
			if feedbackFor(result) == fbOffline {
				phase = "OFFLINE"
			}
			i.set(ctx, phase)
		}
		localVoiceFeedback(ctx, result, *doPlay && *indicate)
	}()
	var b []byte
	if *rec && *pdm {
		if e = standaloneReady(); e != nil {
			return e
		}
		b, e = i.recordWithReady(ctx, *seconds)
	} else if *rec {
		i.set(ctx, "LISTENING")
		b, e = record(ctx, *seconds)
	} else if *file == "-" {
		stopRead := context.AfterFunc(ctx, func() { _ = os.Stdin.Close() })
		defer stopRead()
		b, e = bounded(os.Stdin, maxInput)
	} else {
		r, er := os.Open(*file)
		if er != nil {
			return er
		}
		b, e = bounded(r, maxInput)
		r.Close()
	}
	if e != nil {
		return e
	}
	defer clear(b)
	if ctx.Err() != nil || !micEnabled() {
		return errors.New("cancelled by hardware mute")
	}
	i.set(ctx, "THINKING")
	var audio []byte
	supported, checkErr := c.turnSupported(ctx)
	if checkErr != nil {
		return checkErr
	}
	if supported {
		audio, e = c.turnSession(ctx, b, *execute, *session)
	} else {
		if *session != "" {
			return errors.New("server does not support dialogue turns")
		}
		var text, answer string
		text, e = c.stt(ctx, b)
		if e == nil && ctx.Err() == nil && micEnabled() {
			answer, e = c.answer(ctx, text, *execute)
		}
		if e == nil && ctx.Err() == nil && micEnabled() {
			audio, e = c.tts(ctx, answer)
		}
	}
	clear(b)
	if e != nil {
		return e
	}
	if ctx.Err() != nil || !micEnabled() {
		return errors.New("cancelled by hardware mute")
	}
	if len(audio) == 0 {
		return errors.New("empty synthesized response")
	}
	defer clear(audio)
	if ctx.Err() != nil || !micEnabled() {
		return errors.New("cancelled by hardware mute")
	}
	if *out != "" {
		if e = atomicWrite(*out, audio); e != nil {
			return e
		}
	}
	if *doPlay {
		i.set(ctx, "SPEAKING")
		if e = playSpeechAtVolume(ctx, audio, categoryVolume(c.cfg.StateDir, "speech")); e != nil {
			return e
		}
	}
	fmt.Println("voice request complete")
	return nil
}
func alarmWAV() []byte {
	const rate = 16000
	frames := rate * 2
	out := make([]byte, 44+frames*2)
	copy(out, "RIFF")
	binary.LittleEndian.PutUint32(out[4:], uint32(len(out)-8))
	copy(out[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(out[16:], 16)
	binary.LittleEndian.PutUint16(out[20:], 1)
	binary.LittleEndian.PutUint16(out[22:], 1)
	binary.LittleEndian.PutUint32(out[24:], rate)
	binary.LittleEndian.PutUint32(out[28:], rate*2)
	binary.LittleEndian.PutUint16(out[32:], 2)
	binary.LittleEndian.PutUint16(out[34:], 16)
	copy(out[36:], "data")
	binary.LittleEndian.PutUint32(out[40:], uint32(frames*2))
	for i := 0; i < frames; i++ {
		t := float64(i) / rate
		v := 0.0
		if int(t*4)%2 == 0 {
			v = math.Sin(2*math.Pi*660*t) * 13000
		}
		binary.LittleEndian.PutUint16(out[44+i*2:], uint16(int16(v)))
	}
	return out
}
func main() {
	f := flag.NewFlagSet("yagpt-station", flag.ContinueOnError)
	path := f.String("config", defaultConfig, "config file")
	if e := f.Parse(os.Args[1:]); e != nil {
		os.Exit(2)
	}
	args := f.Args()
	if len(args) == 0 {
		fmt.Println("yagpt-station", clientVersion, "status | text | talk | tts | serve | wake-test -model MODEL FILE... | spotify-profile [--stage]")
		return
	}
	if args[0] == "wake-test" {
		if err := runWakeTest(args[1:], os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	if args[0] == "version" {
		fmt.Println(clientVersion)
		return
	}
	if args[0] == "doctor" {
		if e := runDoctor(*path, args[1:]); e != nil {
			log.Fatal(e)
		}
		return
	}
	if args[0] == "update-verify" || args[0] == "update-apply" || args[0] == "update-rollback" {
		if e := runUpdateCommand(args[0], args[1:]); e != nil {
			log.Fatal(e)
		}
		return
	}
	cfg, e := loadConfig(*path)
	if e != nil {
		log.Fatal(e)
	}
	c, e := newClient(cfg)
	if e != nil {
		log.Fatal(e)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch args[0] {
	case "spotify-profile":
		e = c.readSpotifyProfile(ctx, args[1:])
	case "lighting-profile":
		e = c.readLightingProfile(ctx, args[1:])
	case "status":
		var h heartbeat
		h, e = c.status(ctx)
		if e == nil {
			_ = json.NewEncoder(os.Stdout).Encode(h)
		}
	case "text":
		if len(args) < 2 {
			e = errors.New("text requires a question")
			break
		}
		var reply string
		reply, e = c.answer(ctx, strings.Join(args[1:], " "), false)
		if e == nil {
			fmt.Println(reply)
		}
	case "talk":
		e = runTalk(ctx, c, args[1:])
	case "wake-gpt-trial":
		e = runGPTWakeTrial(ctx, c, args[1:])
	case "dialog-close":
		if len(args) != 2 || !opaqueJobID.MatchString(args[1]) {
			e = errors.New("invalid dialogue ID")
			break
		}
		e = c.json(ctx, "DELETE", "/dialog-sessions/"+args[1], nil, nil)
	case "tts":
		fs := flag.NewFlagSet("tts", flag.ContinueOnError)
		text := fs.String("text", "", "text")
		out := fs.String("out", "", "output WAV")
		if e = fs.Parse(args[1:]); e != nil {
			break
		}
		if *text == "" || *out == "" {
			e = errors.New("tts requires --text and --out")
			break
		}
		var b []byte
		b, e = c.tts(ctx, *text)
		if e == nil {
			e = atomicWrite(*out, b)
		}
	case "serve":
		e = serve(ctx, c, args[1:])
	case "spotifyd-run":
		e = runSpotifydOnDemand(ctx, c, args[1:])
	default:
		e = errors.New("unknown command")
	}
	if e != nil {
		log.Fatal(e)
	}
}

func audioLock(dir string) (func(), error) {
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	f, e := os.OpenFile(filepath.Join(dir, "audio.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		f.Close()
		return nil, errors.New("station request already active")
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, nil
}
