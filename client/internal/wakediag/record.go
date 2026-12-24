// Package wakediag shares the fixed-width local status file between station processes.
// There is deliberately no field capable of carrying audio, transcript or error text.
package wakediag

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const Dir = "/tmp/yagpt-wake"
const filename = "last-capture.status"

var bad = errors.New("invalid wake diagnostic")
var modes = [...]string{"", "listen", "dialog"}
var results = [...]string{"", "accepted", "display_unavailable", "muted", "busy", "no_speech", "packet_dropout", "cancelled", "dispatch_ok", "dispatch_error", "audio_unavailable"}

type Record struct {
	Mode, Result string
	ElapsedMS    int64
}

func index(xs []string, s string) byte {
	for i := 1; i < len(xs); i++ {
		if xs[i] == s {
			return byte(i)
		}
	}
	return 0
}
func safeDir(dir string, uid uint32) bool {
	s, e := os.Lstat(dir)
	if e != nil || !s.IsDir() || s.Mode().Perm() != 0700 {
		return false
	}
	p, e := filepath.EvalSymlinks(dir)
	return e == nil && p == dir && filepath.IsAbs(dir) && s.Sys().(*syscall.Stat_t).Uid == uid
}
func Write(dir string, r Record) error { return write(dir, 0, r) }
func write(dir string, uid uint32, r Record) error {
	m, v := index(modes[:], r.Mode), index(results[:], r.Result)
	if m == 0 || v == 0 || r.ElapsedMS < 0 || r.ElapsedMS > 300000 || !safeDir(dir, uid) {
		return bad
	}
	f, e := os.CreateTemp(dir, ".capture-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	var b [7]byte
	b[0], b[1], b[2] = 1, m, v
	binary.BigEndian.PutUint32(b[3:], uint32(r.ElapsedMS))
	_, e = f.Write(b[:])
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(f.Name(), filepath.Join(dir, filename))
}
func Read(dir string, now time.Time) (Record, bool) { return read(dir, 0, now) }
func read(dir string, uid uint32, now time.Time) (Record, bool) {
	var zero Record
	if !safeDir(dir, uid) {
		return zero, false
	}
	f, e := os.OpenFile(filepath.Join(dir, filename), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return zero, false
	}
	defer f.Close()
	s, e := f.Stat()
	if e != nil || !s.Mode().IsRegular() || s.Mode().Perm() != 0600 || s.Size() != 7 {
		return zero, false
	}
	st := s.Sys().(*syscall.Stat_t)
	age := now.Sub(s.ModTime())
	if st.Uid != uid || st.Nlink > 1 || age < -time.Second || age > 10*time.Minute {
		return zero, false
	}
	var b [7]byte
	if _, e = io.ReadFull(f, b[:]); e != nil || b[0] != 1 || b[1] == 0 || int(b[1]) >= len(modes) || b[2] == 0 || int(b[2]) >= len(results) {
		return zero, false
	}
	ms := int64(binary.BigEndian.Uint32(b[3:]))
	if ms > 300000 {
		return zero, false
	}
	return Record{modes[b[1]], results[b[2]], ms}, true
}
