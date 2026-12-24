package wakediag

import (
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

func setup(t *testing.T) (string, uint32) {
	t.Helper()
	d := t.TempDir()
	if e := os.Chmod(d, 0700); e != nil {
		t.Fatal(e)
	}
	return d, uint32(os.Geteuid())
}
func TestRoundtrip(t *testing.T) {
	d, u := setup(t)
	for _, m := range modes[1:] {
		for _, v := range results[1:] {
			r := Record{m, v, 123}
			if e := write(d, u, r); e != nil {
				t.Fatal(e)
			}
			x, ok := read(d, u, time.Now())
			if !ok || x != r {
				t.Fatalf("%v %v", x, ok)
			}
		}
	}
	fs, e := os.ReadDir(d)
	if e != nil || len(fs) != 1 {
		t.Fatal(fs, e)
	}
	s, e := fs[0].Info()
	if e != nil || s.Size() != 7 || s.Mode().Perm() != 0600 {
		t.Fatal(s, e)
	}
}
func TestReject(t *testing.T) {
	d, u := setup(t)
	r := Record{"dialog", "accepted", 15}
	for _, v := range []Record{{"secret", "accepted", 0}, {"listen", "secret", 0}, {"listen", "no_speech", -1}, {"listen", "no_speech", 300001}} {
		if e := write(d, u, v); e == nil {
			t.Fatal(v)
		}
	}
	if e := write(d, u, r); e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(d, filename)
	for _, age := range []time.Duration{-time.Hour, time.Hour} {
		if _, ok := read(d, u, time.Now().Add(age)); ok {
			t.Fatal(age)
		}
	}
	if e := os.Chmod(p, 0644); e != nil {
		t.Fatal(e)
	}
	if _, ok := read(d, u, time.Now()); ok {
		t.Fatal("public")
	}
	if e := os.Remove(p); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink("/dev/null", p); e != nil {
		t.Fatal(e)
	}
	if _, ok := read(d, u, time.Now()); ok {
		t.Fatal("symlink")
	}
	if e := os.Remove(p); e != nil {
		t.Fatal(e)
	}
	if e := syscall.Mkfifo(p, 0600); e != nil {
		t.Fatal(e)
	}
	if _, ok := read(d, u, time.Now()); ok {
		t.Fatal("fifo")
	}
}
func TestAtomic(t *testing.T) {
	d, u := setup(t)
	r := Record{"listen", "busy", 7}
	if e := write(d, u, r); e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if e := write(d, u, r); e != nil {
					t.Error(e)
				}
				if _, ok := read(d, u, time.Now()); !ok {
					t.Error("partial")
				}
			}
		}()
	}
	wg.Wait()
}
