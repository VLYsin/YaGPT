package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func until(t *testing.T, f func() bool) {
	t.Helper()
	until := time.Now().Add(2 * time.Second)
	for time.Now().Before(until) {
		if f() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition timed out")
}
func TestExplicit(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	pcm := filepath.Join(dir, "pcm.sock")
	ctrl := filepath.Join(dir, "control.sock")
	var ok atomic.Bool
	var calls atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan error, 1)
	h := routerHooks{permit: ok.Load, mic: ok.Load, dispatch: func(ctx context.Context, b []byte) error {
		if string(b[:4]) != "RIFF" || len(b) > 44+192000 {
			t.Error("wrong wav")
		}
		calls.Add(1)
		<-ctx.Done()
		return ctx.Err()
	}}
	go func() { ended <- runExplicit(ctx, pcm, h) }()
	until(t, func() bool { _, e := os.Stat(ctrl); return e == nil })
	missing := func() bool { _, e := os.Lstat(pcm); return os.IsNotExist(e) }
	if !missing() {
		t.Fatal("audio accessible before trigger")
	}
	if e := controlClient(ctrl, "listen"); e == nil {
		t.Fatal("muted trigger accepted")
	}
	ok.Store(true)
	// A valid challenge from a closed connection cannot authorize the next client.
	c, e := net.Dial("unix", ctrl)
	if e != nil {
		t.Fatal(e)
	}
	r := bufio.NewReader(c)
	nonce, _ := r.ReadString('\n')
	c.Close()
	c, e = net.Dial("unix", ctrl)
	if e != nil {
		t.Fatal(e)
	}
	r = bufio.NewReader(c)
	r.ReadString('\n')
	fmt.Fprintf(c, "listen %s", nonce)
	msg, _ := r.ReadString('\n')
	c.Close()
	if msg != "invalid\n" || !missing() {
		t.Fatal("replay", msg)
	}
	// Wrong nonce and stale challenge cannot arm; malformed commands also fail locally.
	c, e = net.Dial("unix", ctrl)
	if e != nil {
		t.Fatal(e)
	}
	r = bufio.NewReader(c)
	nonce, _ = r.ReadString('\n')
	time.Sleep(2100 * time.Millisecond)
	fmt.Fprintf(c, "listen %s", nonce)
	reply, _ := r.ReadString('\n')
	c.Close()
	if reply == "ok\n" || !missing() {
		t.Fatal("expired challenge accepted")
	}
	if e = controlClient(ctrl, "record"); e == nil {
		t.Fatal("unknown verb accepted")
	}
	trigger := func() {
		t.Helper()
		if e := controlClient(ctrl, "listen"); e != nil {
			t.Fatal(e)
		}
	}
	trigger()
	if e := controlClient(ctrl, "listen"); e == nil {
		t.Fatal("duplicate trigger accepted")
	}
	if e = controlClient(ctrl, "cancel"); e != nil {
		t.Fatal(e)
	}
	until(t, missing)
	if calls.Load() != 0 {
		t.Fatal("cancel dispatched")
	}
	// After hardware mute, not even an empty recording may be dispatched.
	trigger()
	ok.Store(false)
	until(t, missing)
	if calls.Load() != 0 {
		t.Fatal("muted dispatch")
	}
	ok.Store(true)
	trigger()
	a, e := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: pcm, Net: "unixgram"})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	for i := 0; i < 110; i++ {
		var p [packetSize]byte
		copy(p[:], "RWK1")
		binary.LittleEndian.PutUint32(p[4:], 42)
		binary.LittleEndian.PutUint32(p[8:], uint32(i))
		binary.LittleEndian.PutUint32(p[12:], 48000)
		if i < 25 {
			for n := 16; n < len(p); n += 2 {
				binary.LittleEndian.PutUint16(p[n:], 1800)
			}
		}
		if _, e = a.Write(p[:]); e != nil {
			break
		}
	}
	until(t, func() bool { return calls.Load() == 1 && missing() })
	if e = controlClient(ctrl, "listen"); e == nil {
		t.Fatal("duplicate during dispatch")
	}
	ok.Store(false)
	until(t, func() bool {
		e := controlClient(ctrl, "listen")
		return e != nil && strings.Contains(e.Error(), "muted")
	})
	cancel()
	if e := <-ended; e != nil {
		t.Fatal(e)
	}
	if !missing() {
		t.Fatal("audio socket remained open")
	}
}
func TestExplicitPathSafety(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0755)
	p := filepath.Join(dir, "pcm.sock")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if runExplicit(ctx, p, routerHooks{}) == nil {
		t.Fatal("accepted nonprivate parent")
	}
	os.Chmod(dir, 0700)
	if e := os.WriteFile(p, []byte("existing"), 0600); e != nil {
		t.Fatal(e)
	}
	if runExplicit(ctx, p, routerHooks{}) == nil {
		t.Fatal("removed unrelated file")
	}
	b, _ := os.ReadFile(p)
	if string(b) != "existing" {
		t.Fatal("modified file")
	}
}

func TestExplicitPingNeverBindsPCM(t *testing.T) {
	dir := t.TempDir()
	_ = os.Chmod(dir, 0700)
	pcm, ctrl := filepath.Join(dir, "pcm.sock"), filepath.Join(dir, "control.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan error, 1)
	go func() {
		ended <- runExplicit(ctx, pcm, routerHooks{permit: func() bool { return true }, mic: func() bool { return true }, dispatch: func(context.Context, []byte) error { t.Error("unexpected dispatch"); return nil }})
	}()
	until(t, func() bool { _, e := os.Stat(ctrl); return e == nil })
	for i := 0; i < 5; i++ {
		if e := controlClient(ctrl, "ping"); e != nil {
			t.Fatal(e)
		}
		if _, e := os.Lstat(pcm); !os.IsNotExist(e) {
			t.Fatal("ping armed capture")
		}
	}
	cancel()
	if e := <-ended; e != nil {
		t.Fatal(e)
	}
}
