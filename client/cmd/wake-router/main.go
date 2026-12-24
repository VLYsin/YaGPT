package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type detector struct {
	send   chan frame
	events chan wakeEvent
	exited chan error
	cancel context.CancelFunc
}

func launchDetector(parent context.Context, executable string) (*detector, error) {
	ctx, cancel := context.WithCancel(parent)
	cmd := exec.CommandContext(ctx, executable)
	in, e := cmd.StdinPipe()
	if e != nil {
		cancel()
		return nil, e
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		cancel()
		return nil, e
	}
	cmd.Stderr = io.Discard
	if e = cmd.Start(); e != nil {
		cancel()
		return nil, e
	}
	d := &detector{send: make(chan frame, 8), events: make(chan wakeEvent, 4), exited: make(chan error, 1), cancel: cancel}
	go func() {
		defer in.Close()
		var b [8 + 320]byte
		for {
			select {
			case <-ctx.Done():
				return
			case p := <-d.send:
				binary.LittleEndian.PutUint32(b[:4], p.epoch)
				binary.LittleEndian.PutUint32(b[4:8], p.seq)
				for i, v := range p.pcm {
					binary.LittleEndian.PutUint16(b[8+i*2:], uint16(v))
				}
				if _, e = in.Write(b[:]); e != nil {
					cancel()
					return
				}
			}
		}
	}()
	go func() {
		scan := bufio.NewScanner(out)
		scan.Buffer(make([]byte, 256), 256)
		for scan.Scan() {
			f := strings.Fields(scan.Text())
			if len(f) != 3 || f[0] != "WAKE" {
				continue
			}
			ep, e1 := strconv.ParseUint(f[1], 10, 32)
			seq, e2 := strconv.ParseUint(f[2], 10, 32)
			if e1 != nil || e2 != nil {
				continue
			}
			select {
			case d.events <- wakeEvent{uint32(ep), uint32(seq)}:
			default:
			}
		}
		cancel()
	}()
	go func() { d.exited <- cmd.Wait(); cancel() }()
	return d, nil
}
func hardwareMic() bool {
	dir, e := os.ReadFile("/sys/class/gpio/gpio414/direction")
	if e != nil || strings.TrimSpace(string(dir)) != "in" {
		return false
	}
	b, e := os.ReadFile("/sys/class/gpio/gpio414/value")
	return e == nil && strings.TrimSpace(string(b)) == "1"
}
func permitted() bool {
	if !hardwareMic() {
		return false
	}
	b, e := os.ReadFile("/sys/class/gpio/gpio414/value")
	if e != nil || strings.TrimSpace(string(b)) != "1" {
		return false
	}
	a, e := os.ReadFile("/proc/asound/card0/pcm0p/sub0/status")
	return e == nil && strings.TrimSpace(string(a)) == "closed"
}
func privateDir(dir string) bool {
	st, e := os.Lstat(dir)
	if e != nil || !st.IsDir() || st.Mode().Perm() != 0700 {
		return false
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || sys.Uid != uint32(os.Geteuid()) {
		return false
	}
	resolved, e := filepath.EvalSymlinks(dir)
	return e == nil && resolved == dir && filepath.IsAbs(dir)
}
func acquire(path string) (func(), error) {
	dir := filepath.Dir(path)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	if !privateDir(dir) {
		return nil, errors.New("wake socket directory must be private and owned")
	}
	f, e := os.OpenFile(filepath.Join(dir, "router.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		f.Close()
		return nil, errors.New("wake router already running")
	}
	return func() { f.Close() }, nil
}
func removeSocket(path string) error {
	st, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	if st.Mode()&os.ModeSocket == 0 {
		return errors.New("non-socket at socket path")
	}
	return os.Remove(path)
}
func bindPCM(path string) (*net.UnixConn, func(), error) {
	if e := removeSocket(path); e != nil {
		return nil, nil, e
	}
	c, e := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if e != nil {
		return nil, nil, e
	}
	clean := func() { c.Close(); os.Remove(path) }
	if e = os.Chmod(path, 0600); e != nil {
		clean()
		return nil, nil, e
	}
	return c, clean, nil
}
func socket(path string) (*net.UnixConn, func(), error) {
	release, e := acquire(path)
	if e != nil {
		return nil, nil, e
	}
	c, clean, e := bindPCM(path)
	if e != nil {
		release()
		return nil, nil, e
	}
	return c, func() { clean(); release() }, nil
}

type indicator struct {
	path   string
	cancel context.CancelFunc
	done   chan struct{}
}

func (i *indicator) start(ctx context.Context) {
	if i.cancel != nil {
		return
	}
	if os.WriteFile(i.path, []byte("LISTENING\n"), 0600) != nil {
		return
	}
	c, cancel := context.WithCancel(ctx)
	i.cancel = cancel
	i.done = make(chan struct{})
	go func() {
		defer close(i.done)
		p := exec.CommandContext(c, "/data/opt/bin/yagpt-station-display", "phase", i.path, "LISTENING")
		p.Cancel = func() error { return p.Process.Signal(syscall.SIGTERM) }
		p.WaitDelay = time.Second
		_ = p.Run()
	}()
}

// A listening window cannot start until the dedicated display worker has
// actually drawn and verified the first frame. It must remain alive while PCM is accepted.
func (i *indicator) startReady(ctx context.Context) error {
	if i.cancel != nil || !privateDir(filepath.Dir(i.path)) {
		return errors.New("indicator path unavailable")
	}
	f, e := os.OpenFile(i.path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return e
	}
	_, e = f.WriteString("LISTENING\n")
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	c, cancel := context.WithCancel(ctx)
	p := exec.CommandContext(c, "/data/opt/bin/yagpt-station-display", "phase", i.path, "LISTENING", "--ready")
	p.Cancel = func() error { return p.Process.Signal(syscall.SIGTERM) }
	p.WaitDelay = time.Second
	out, e := p.StdoutPipe()
	if e != nil {
		cancel()
		return e
	}
	if e = p.Start(); e != nil {
		cancel()
		return e
	}
	i.cancel = cancel
	i.done = make(chan struct{})
	ready := make(chan bool, 1)
	go func() {
		line, e := bufio.NewReader(io.LimitReader(out, 16)).ReadString('\n')
		ready <- e == nil && line == "READY\n"
		_ = p.Wait()
		close(i.done)
	}()
	select {
	case ok := <-ready:
		if ok {
			select {
			case <-i.done:
			default:
				return nil
			}
		}
	case <-ctx.Done():
	case <-time.After(800 * time.Millisecond):
	}
	i.stop()
	return errors.New("visible listening indicator not ready")
}
func (i *indicator) alive() bool {
	if i == nil {
		return true
	}
	if i.cancel == nil {
		return false
	}
	select {
	case <-i.done:
		return false
	default:
		return true
	}
}
func (i *indicator) stop() {
	if i.cancel != nil {
		_ = os.WriteFile(i.path, []byte("IDLE\n"), 0600)
		i.cancel()
		<-i.done
		i.cancel = nil
	}
}

type readyDisplay interface {
	startReady(context.Context) error
	alive() bool
	stop()
}

type routerHooks struct {
	dialog          bool
	dispatchSession func(context.Context, []byte, string) error
	closeSession    func(string)
	displayFactory  func(string) readyDisplay
	permit          func() bool
	mic             func() bool
	dispatch        func(context.Context, []byte) error
	indicator       bool
}

func liveHooks(clientPath string) routerHooks {
	dispatch := func(req context.Context, b []byte, session string) error {
		args := []string{"talk", "--file", "-", "--play", "--execute", "--indicator"}
		if session != "" {
			args = append(args, "--session-id", session)
		}
		cmd := exec.CommandContext(req, clientPath, args...)
		cmd.Stdin = bytes.NewReader(b)
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
		cmd.WaitDelay = 3 * time.Second
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
		return cmd.Run()
	}
	return routerHooks{permit: permitted, mic: hardwareMic, indicator: true, dispatch: func(ctx context.Context, b []byte) error { return dispatch(ctx, b, "") }, dispatchSession: dispatch, closeSession: func(id string) {
		ctx, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		cmd := exec.CommandContext(ctx, clientPath, "dialog-close", id)
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
		_ = cmd.Run()
	}}
}

func run(ctx context.Context, path, detectorPath string, h routerHooks) error {
	c, cleanup, e := socket(path)
	if e != nil {
		return e
	}
	defer cleanup()
	d, e := launchDetector(ctx, detectorPath)
	if e != nil {
		return e
	}
	defer d.cancel()
	raw := make(chan rawFrame, 16)
	go func() {
		var b [packetSize + 1]byte
		for {
			n, _, e := c.ReadFromUnix(b[:])
			if e != nil {
				return
			}
			f, ok := decodePacket(b[:n])
			clear(b[:])
			if !ok {
				continue
			}
			select {
			case raw <- f:
			default:
			}
		}
	}()
	r := newRouter()
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	i := &indicator{path: filepath.Join(filepath.Dir(path), "phase")}
	defer i.stop()
	done := make(chan error, 1)
	var cancelRequest context.CancelFunc
	var lastFrame time.Time
	permitCached := h.permit()
	for {
		select {
		case <-ctx.Done():
			if cancelRequest != nil {
				cancelRequest()
				select {
				case <-done:
				case <-time.After(4 * time.Second):
				}
			}
			return nil
		case e := <-d.exited:
			if cancelRequest != nil {
				cancelRequest()
				select {
				case <-done:
				case <-time.After(4 * time.Second):
				}
			}
			return fmt.Errorf("detector stopped: %v", e)
		case <-t.C:
			now := time.Now()
			permitCached = h.permit()
			if !permitCached {
				if cancelRequest != nil { // speaker playback from our own request is permitted; check actual mute separately.
					if !h.mic() {
						cancelRequest()
					}
				} else if r.mode != "idle" || r.have {
					r.reset(now)
					i.stop()
				}
			}
			if r.mode == "record" && now.Sub(lastFrame) > 400*time.Millisecond {
				r.reset(now)
				i.stop()
			}
		case ev := <-d.events:
			if cancelRequest == nil && time.Since(lastFrame) < 300*time.Millisecond && r.activate(ev, time.Now(), h.permit()) {
				if h.indicator {
					i.start(ctx)
				}
			}
		case f := <-raw:
			now := time.Now()
			lastFrame = now
			if cancelRequest != nil {
				continue
			}
			old := r.mode
			p, reply := r.consume(f, now, permitCached)
			if p != nil {
				select {
				case d.send <- *p:
				default:
					r.reset(now)
				}
			}
			if old == "record" && r.mode != "record" {
				i.stop()
			}
			if len(reply) > 0 {
				if !h.permit() {
					clear(reply)
					r.complete(now)
					continue
				}
				req, cancel := context.WithTimeout(ctx, 115*time.Second)
				cancelRequest = cancel
				go func(b []byte) { defer clear(b); done <- h.dispatch(req, b) }(reply)
			}
		case e := <-done:
			if cancelRequest != nil {
				cancelRequest()
				cancelRequest = nil
			}
			r.complete(time.Now())
			if e != nil {
				log.Print("wake request cancelled or failed")
			} else {
				log.Print("wake request complete")
			}
		}
	}
}

// Explicit control is local only. A single-use per-connection challenge ensures a
// delayed/replayed socket write cannot authorize a future microphone recording.
func explicitOperation(v string) (op, session string, ok bool) {
	switch v {
	case "listen", "cancel", "ping", "ping-dialog", "dialog":
		return v, "", true
	}
	if x, found := strings.CutPrefix(v, "dialog:"); found && len(x) == 32 && strings.Trim(x, "0123456789abcdef") == "" {
		return "dialog", x, true
	}
	return "", "", false
}
func controlClient(path, op string) error {
	if _, _, ok := explicitOperation(op); !ok || !privateDir(filepath.Dir(path)) {
		return errors.New("invalid local control")
	}
	c, e := net.DialTimeout("unix", path, time.Second)
	if e != nil {
		return e
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	r := bufio.NewReader(io.LimitReader(c, 128))
	nonce, e := r.ReadString('\n')
	if e != nil || len(nonce) != 33 {
		return errors.New("invalid challenge")
	}
	if _, e = hex.DecodeString(nonce[:32]); e != nil {
		return e
	}
	if _, e = fmt.Fprintf(c, "%s %s", op, nonce); e != nil {
		return e
	}
	line, e := r.ReadString('\n')
	if e != nil {
		return e
	}
	if line != "ok\n" {
		return errors.New(strings.TrimSpace(line))
	}
	return nil
}

type explicitCmd struct {
	op      string
	reply   chan string
	expires time.Time
	session string
}

func handlePeer(ctx context.Context, c *net.UnixConn, requests chan<- explicitCmd) {
	defer c.Close()
	raw, e := c.SyscallConn()
	if e != nil {
		return
	}
	authorized := false
	e = raw.Control(func(fd uintptr) {
		p, e := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		authorized = e == nil && p.Uid == uint32(os.Geteuid())
	})
	if e != nil || !authorized {
		return
	}
	expires := time.Now().Add(2 * time.Second)
	c.SetDeadline(expires)
	var key [16]byte
	if _, e = rand.Read(key[:]); e != nil {
		return
	}
	nonce := hex.EncodeToString(key[:])
	if _, e = fmt.Fprintln(c, nonce); e != nil {
		return
	}
	line, e := bufio.NewReader(io.LimitReader(c, 128)).ReadString('\n')
	if e != nil {
		return
	}
	op, token, ok := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
	canonical, session, valid := explicitOperation(op)
	if !ok || token != nonce || !valid {
		fmt.Fprintln(c, "invalid")
		return
	}
	req := explicitCmd{op: canonical, reply: make(chan string, 1), expires: expires, session: session}
	select {
	case requests <- req:
	case <-ctx.Done():
		return
	default:
		fmt.Fprintln(c, "busy")
		return
	}
	select {
	case msg := <-req.reply:
		fmt.Fprintln(c, msg)
	case <-ctx.Done():
		return
	case <-time.After(time.Until(expires)):
		return
	}
}

// readUtterance owns neither the socket nor display; caller must close both before dispatch.
func readUtterance(ctx context.Context, c *net.UnixConn, h routerHooks, visible func() bool) ([]byte, error) {
	now := time.Now()
	r := newRouter()
	r.mode = "record"
	r.threshold = 112
	r.samples = make([]int16, 0, maxCaptureFrames*frameSamples)
	defer r.reset(time.Now())

	last := now
	for ctx.Err() == nil && h.permit() && visible() && time.Since(now) < 7*time.Second {
		c.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
		var b [packetSize + 1]byte
		n, _, e := c.ReadFromUnix(b[:])
		if e != nil {
			if er, ok := e.(net.Error); ok && er.Timeout() && time.Since(last) < 400*time.Millisecond {
				continue
			}
			return nil, e
		}
		f, ok := decodePacket(b[:n])
		clear(b[:])
		if !ok {
			if time.Since(last) > 400*time.Millisecond {
				return nil, errFollowupGate
			}
			continue
		}
		if time.Since(last) > 400*time.Millisecond {
			return nil, errFollowupGate
		}
		last = time.Now()
		if r.have && (r.stream != f.stream || r.last+1 != f.seq) {
			return nil, errFollowupGate
		}
		_, out := r.consume(f, last, true)
		clear(f.samples[:])
		if len(out) > 0 {
			if ctx.Err() != nil || !h.permit() || !visible() {
				clear(out)
				return nil, errFollowupGate
			}
			return out, nil
		}
		if r.mode != "record" {
			return nil, nil
		}
	}
	return nil, errFollowupGate
}
func explicitCapture(ctx context.Context, c *net.UnixConn, clean func(), h routerHooks, indicator *indicator) {
	defer clean()
	if indicator != nil {
		defer indicator.stop()
	}
	out, _ := readUtterance(ctx, c, h, indicator.alive)
	clean()
	defer clear(out)
	if len(out) == 0 || !indicator.alive() {
		return
	}
	if indicator != nil {
		indicator.stop()
	}
	if ctx.Err() != nil || !h.permit() {
		return
	}
	req, cancel := context.WithTimeout(ctx, 115*time.Second)
	defer cancel()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		tick := time.NewTicker(80 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-req.Done():
				return
			case <-tick.C:
				if !h.mic() {
					cancel()
					return
				}
			}
		}
	}()
	_ = h.dispatch(req, out)
}

// Each turn dispatches independently; no implicit cloud conversation, transcript or
// conversation identifier is retained. Sharing model context needs separate opt-in.
func dialogJob(ctx context.Context, pcm string, h routerHooks, r explicitCmd) {
	if r.session != "" {
		if h.dispatchSession == nil || h.closeSession == nil {
			r.reply <- "not-ready"
			return
		}
		defer h.closeSession(r.session)
		h.dispatch = func(ctx context.Context, b []byte) error { return h.dispatchSession(ctx, b, r.session) }
	}
	controller := followupController{}
	var display readyDisplay
	ack := sync.OnceFunc(func() { r.reply <- "ok" })
	accepted := false
	res := controller.run(ctx, newFollowupGrant(r.op, r.expires), followupConfig{true, 2, 30 * time.Second, 5 * time.Second}, followupHooks{
		mic: h.mic, ready: h.permit,
		indicator: func(s context.Context) (func(), error) {
			path := filepath.Join(filepath.Dir(pcm), "phase")
			if h.displayFactory != nil {
				display = h.displayFactory(path)
			} else {
				display = &indicator{path: path}
			}
			if e := display.startReady(s); e != nil {
				return nil, e
			}
			return display.stop, nil
		},
		capture: func(s context.Context) ([]byte, error) {
			if s.Err() != nil || !display.alive() || !h.permit() || (!accepted && !time.Now().Before(r.expires)) {
				return nil, errFollowupGate
			}
			c, clean, e := bindPCM(pcm)
			if e != nil {
				return nil, e
			}
			defer clean()
			if (!accepted && !time.Now().Before(r.expires)) || s.Err() != nil || !display.alive() || !h.permit() {
				return nil, errFollowupGate
			}
			accepted = true
			ack()
			return readUtterance(s, c, h, display.alive)
		}, answer: h.dispatch})
	if !accepted {
		r.reply <- "not-ready"
	}
	log.Printf("explicit dialog ended: %s (%d replies)", res.Reason, res.Replied)
}
func runExplicit(ctx context.Context, pcm string, h routerHooks) error {
	if filepath.Base(pcm) == "control.sock" {
		return errors.New("audio and control paths must differ")
	}
	release, e := acquire(pcm)
	if e != nil {
		return e
	}
	defer release()
	if e = removeSocket(pcm); e != nil {
		return e
	}
	dir := filepath.Dir(pcm)
	path := filepath.Join(dir, "control.sock")
	if e = removeSocket(path); e != nil {
		return e
	}
	l, e := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if e != nil {
		return e
	}
	defer l.Close()
	if e = os.Chmod(path, 0600); e != nil {
		return e
	}
	requests := make(chan explicitCmd, 1)
	go func() {
		for {
			c, e := l.AcceptUnix()
			if e != nil {
				return
			}
			handlePeer(ctx, c, requests)
		}
	}()
	var cancel context.CancelFunc
	var done chan struct{}
	for {
		select {
		case <-ctx.Done():
			if cancel != nil {
				cancel()
				<-done
			}
			return nil
		case <-done:
			cancel()
			cancel = nil
			done = nil
		case r := <-requests:
			if time.Now().After(r.expires) {
				r.reply <- "expired"
				continue
			}
			if r.op == "ping" || r.op == "ping-dialog" {
				if cancel == nil && h.permit() && (r.op == "ping" || h.dialog) {
					r.reply <- "ok"
				} else {
					r.reply <- "not-ready"
				}
				continue
			}
			if r.op == "cancel" {
				if cancel != nil {
					cancel()
				}
				r.reply <- "ok"
				continue
			}
			if cancel != nil {
				r.reply <- "busy"
				continue
			}
			if !h.permit() {
				r.reply <- "muted-or-playback"
				continue
			}
			child, stop := context.WithCancel(ctx)
			if r.op == "dialog" {
				if !h.dialog {
					stop()
					r.reply <- "dialog-disabled"
					continue
				}
				cancel = stop
				done = make(chan struct{})
				go func(finished chan struct{}, job explicitCmd) { defer close(finished); dialogJob(child, pcm, h, job) }(done, r)
				continue
			}
			var display *indicator
			if h.indicator {
				display = &indicator{path: filepath.Join(dir, "phase")}
				if e := display.startReady(child); e != nil {
					stop()
					r.reply <- "indicator-unavailable"
					continue
				}
			}
			if time.Now().After(r.expires) || !h.permit() || !display.alive() {
				if display != nil {
					display.stop()
				}
				stop()
				r.reply <- "not-ready"
				continue
			}
			c, clean, e := bindPCM(pcm)
			if e != nil {
				if display != nil {
					display.stop()
				}
				stop()
				r.reply <- "audio-unavailable"
				continue
			}
			cancel = stop
			done = make(chan struct{})
			go func(finished chan struct{}) {
				defer close(finished)
				explicitCapture(child, c, sync.OnceFunc(clean), h, display)
			}(done)
			r.reply <- "ok"
		}
	}
}
func main() {
	p := flag.String("socket", "/tmp/yagpt-wake/pcm.sock", "local tap socket")
	d := flag.String("detector", "", "explicit executable implementing PCM-frame protocol")
	c := flag.String("client", "/data/opt/bin/yagpt-station", "installed station client")
	explicit := flag.Bool("explicit-only", false, "only accept a local one-shot listen command")
	dialog := flag.Bool("allow-dialog", false, "allow explicit two-turn dialog (requires explicit-only)")
	control := flag.String("trigger", "", "send local listen, dialog, cancel or read-only ping command")
	supervised := flag.Bool("supervised", false, "terminate if station supervisor dies")
	flag.Parse()
	if *supervised {
		runtime.LockOSThread()
		parent := os.Getppid()
		if parent <= 1 {
			log.Fatal("supervisor unavailable")
		}
		if _, _, errno := syscall.Syscall6(syscall.SYS_PRCTL, 1, uintptr(syscall.SIGTERM), 0, 0, 0, 0); errno != 0 || os.Getppid() != parent {
			log.Fatal("supervisor parent-death guard unavailable")
		}
	}
	if *control != "" {
		if e := controlClient(filepath.Join(filepath.Dir(*p), "control.sock"), *control); e != nil {
			log.Fatal(e)
		}
		return
	}
	if *dialog && !*explicit {
		log.Fatal("allow-dialog requires explicit-only")
	}
	if (*d == "") != *explicit {
		log.Fatal("detector required; no capture enabled")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *explicit {
		h := liveHooks(*c)
		h.dialog = *dialog
		if e := runExplicit(ctx, *p, h); e != nil {
			log.Fatal(e)
		}
		return
	}
	if e := run(ctx, *p, *d, liveHooks(*c)); e != nil {
		log.Fatal(e)
	}
}
