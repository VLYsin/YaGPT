package main

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

type fixtureDisplay struct {
	visible *atomic.Bool
	ready   func() error
}

func (d fixtureDisplay) startReady(context.Context) error { return d.ready() }
func (d fixtureDisplay) alive() bool                      { return d.visible.Load() }
func (d fixtureDisplay) stop()                            { d.visible.Store(false) }

func TestDialogLocalJob(t *testing.T) {
	for _, mode := range []string{"disabled", "indicator-failed", "display-lost", "two-turn", "dispatch-failed"} {
		t.Run(mode, func(t *testing.T) {
			dir, e := os.MkdirTemp("", "dlg")
			if e != nil {
				t.Fatal(e)
			}
			defer os.RemoveAll(dir)
			pcm, ctrl := filepath.Join(dir, "pcm.sock"), filepath.Join(dir, "control.sock")
			missing := func() bool { _, e := os.Lstat(pcm); return os.IsNotExist(e) }
			var vis atomic.Bool
			var calls, starts atomic.Int32
			ctx, cancel := context.WithCancel(context.Background())
			ended := make(chan error, 1)
			hooks := routerHooks{dialog: mode != "disabled", permit: func() bool { return true }, mic: func() bool { return true },
				displayFactory: func(string) readyDisplay {
					return fixtureDisplay{&vis, func() error {
						if !missing() {
							t.Error("capture before indicator ready")
						}
						starts.Add(1)
						if mode == "indicator-failed" {
							return errors.New("failed")
						}
						vis.Store(true)
						return nil
					}}
				},
				dispatch: func(ctx context.Context, b []byte) error {
					if !missing() || vis.Load() || !followupWAV(b, 5*time.Second) {
						t.Error("invalid dispatch lifecycle")
					}
					calls.Add(1)
					if mode == "dispatch-failed" {
						return errors.New("failed")
					}
					return nil
				}}
			go func() { ended <- runExplicit(ctx, pcm, hooks) }()
			defer func() {
				cancel()
				if e := <-ended; e != nil {
					t.Error(e)
				}
			}()
			until(t, func() bool { _, e := os.Stat(ctrl); return e == nil })
			e = controlClient(ctrl, "dialog")
			if mode == "disabled" || mode == "indicator-failed" {
				if e == nil || !missing() || calls.Load() != 0 {
					t.Fatal("armed despite gate")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			if mode == "display-lost" {
				vis.Store(false)
				until(t, missing)
				if calls.Load() != 0 {
					t.Fatal("dispatched after indicator loss")
				}
				return
			}
			turns := 1
			if mode == "two-turn" {
				turns = 2
			}
			for turn := 0; turn < turns; turn++ {
				until(t, func() bool { return starts.Load() == int32(turn+1) && !missing() })
				a, e := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: pcm, Net: "unixgram"})
				if e != nil {
					t.Fatal(e)
				}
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
				a.Close()
				until(t, func() bool { return calls.Load() == int32(turn+1) })
			}
			until(t, func() bool { return controlClient(ctrl, "ping") == nil })
			if !missing() || starts.Load() != int32(turns) {
				t.Fatal("unexpected capture after job")
			}
		})
	}
}
