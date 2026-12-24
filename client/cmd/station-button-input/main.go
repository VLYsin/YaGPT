// station-button-input consumes a manually mapped, trusted local pipe. It never opens evdev.
package main

import (
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
)

const router = "/data/opt/etc/yagpt-client/wake-experimental/yagpt-wake-router"

type gesture struct {
	key              uint16
	down             bool
	start, end, last int64
	first            bool
	cooldown         int64
}

func (g *gesture) clear() { g.down = false; g.first = false }
func (g *gesture) step(t int64, typ, code uint16, v int32) bool {
	if t < g.last {
		g.clear()
		return false
	}
	g.last = t
	if typ == 0 && code == 3 {
		g.clear()
		return false
	}
	if typ != 1 {
		return false
	}
	if code != g.key || t < g.cooldown {
		g.clear()
		return false
	}
	switch v {
	case 1:
		if g.down {
			g.clear()
			return false
		}
		g.down = true
		g.start = t
		if g.first && (t-g.end < 50000 || t-g.end > 400000) {
			g.first = false
		}
	case 0:
		if !g.down || t-g.start < 25000 || t-g.start > 350000 {
			g.clear()
			return false
		}
		g.down = false
		if g.first {
			g.clear()
			g.cooldown = t + 1500000
			return true
		}
		g.first = true
		g.end = t
	default:
		g.clear()
	}
	return false
}
func parse(r io.Reader, bits int, g *gesture, hit func() error) error {
	if bits != 32 && bits != 64 {
		return errors.New("abi must be 32 or 64")
	}
	b := make([]byte, bits/4+8)
	le := binary.LittleEndian
	for {
		_, e := io.ReadFull(r, b)
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return e
		}
		var s, u int64
		if bits == 32 {
			s = int64(int32(le.Uint32(b)))
			u = int64(int32(le.Uint32(b[4:])))
		} else {
			s = int64(le.Uint64(b))
			u = int64(le.Uint64(b[8:]))
		}
		if s < 0 || s > 1<<40 || u < 0 || u >= 1000000 {
			return errors.New("invalid input timestamp")
		}
		p := b[bits/4:]
		if g.step(s*1000000+u, le.Uint16(p), le.Uint16(p[2:]), int32(le.Uint32(p[4:]))) {
			if err := hit(); err != nil {
				return err
			}
		}
	}
}
func run() error {
	dry := flag.Bool("dry-run", false, "parse synthetic stdin only")
	live := flag.Bool("enable", false, "enable nonce listen via root-owned local FIFO")
	key := flag.Int("key", -1, "manually verified unused EV_KEY code")
	bits := flag.Int("abi", 0, "producer input_event ABI: 32 or 64")
	flag.Parse()
	if !*dry && !*live {
		return nil
	}
	if *dry && *live || *key < 1 || *key > 0x2ff || *key == 113 || *key == 114 || *key == 115 || *key == 248 {
		return errors.New("select one mode and a mapped non-volume/non-mute key")
	}
	st, e := os.Stdin.Stat()
	if e != nil {
		return e
	}
	if st.Mode()&os.ModeDevice != 0 {
		return errors.New("device input refused")
	}
	if *live {
		sa, ok := st.Sys().(*syscall.Stat_t)
		if os.Geteuid() != 0 || !ok || sa.Uid != 0 || st.Mode()&os.ModeNamedPipe == 0 || st.Mode().Perm()&0077 != 0 {
			return errors.New("private root FIFO required")
		}
	}
	var last time.Time
	return parse(os.Stdin, *bits, &gesture{key: uint16(*key)}, func() error {
		if *dry {
			fmt.Println("double-tap")
			return nil
		}
		if !last.IsZero() && time.Since(last) < 1500*time.Millisecond {
			return nil
		}
		last = time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, router, "--trigger", "listen").Run()
	})
}
func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
