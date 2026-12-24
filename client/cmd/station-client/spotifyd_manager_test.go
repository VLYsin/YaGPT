package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func makeSpotifyArchive(bin []byte) ([]byte, string, string) {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "./spotifyd", Mode: 0700, Size: int64(len(bin)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(bin)
	_ = tw.Close()
	_ = gz.Close()
	as := sha256.Sum256(b.Bytes())
	es := sha256.Sum256(bin)
	return b.Bytes(), hex.EncodeToString(as[:]), hex.EncodeToString(es[:])
}

func TestExtractVerifiedSpotifyd(t *testing.T) {
	data, as, es := makeSpotifyArchive([]byte("privileged-test-elf"))
	dir := t.TempDir()
	ap := filepath.Join(dir, "spotifyd.tgz")
	if e := os.WriteFile(ap, data, 0600); e != nil {
		t.Fatal(e)
	}
	work, _ := os.MkdirTemp(dir, "x")
	bin, cleanup, e := extractVerifiedSpotifyd(ap, work, as, es)
	if e != nil {
		t.Fatal(e)
	}
	if bin != filepath.Join(work, "spotifyd") {
		t.Fatal(bin)
	}
	if _, _, e = extractVerifiedSpotifyd(ap, work+"2", as, "0000"); e == nil {
		t.Fatal("wrong ELF hash accepted")
	}
	cleanup()
	if _, e = os.Stat(bin); !os.IsNotExist(e) {
		t.Fatal("cleanup did not remove binary")
	}
}

func TestSpotifydRunnerStopsWhenIdle(t *testing.T) {
	dir := t.TempDir()
	p := stagedSpotify{Mode: "staged", Adapter: "spotifyd", Output: "station"}
	p.Settings.Name = "Kitchen"
	v := 40
	p.Settings.Volume = &v
	p.Settings.Bitrate = 160
	raw, _ := json.Marshal(p)
	if e := os.WriteFile(filepath.Join(dir, "spotify-staged.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
	stopped := make(chan struct{})
	r := &spotifydRunner{
		stateDir: dir, idle: 20 * time.Millisecond, poll: 5 * time.Millisecond,
		memAvail: func() (uint64, error) { return 90000, nil },
		busy:     func() bool { return false },
		prepare:  func(string, string) (string, func(), error) { return "/tmp/fake", func() {}, nil },
		start: func(ctx context.Context, bin string, args []string) (func() error, error) {
			if bin != "/tmp/fake" {
				t.Fatal(bin)
			}
			return func() error { close(stopped); <-ctx.Done(); return nil }, nil
		},
		now: time.Now,
	}
	done := make(chan error, 1)
	go func() { done <- r.run(context.Background()) }()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runner did not stop")
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("process was not stopped")
	}
}
