package main

import (
	"context"
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestSyntheticDatagramPipeline(t *testing.T) {
	if _, e := os.Stat("/usr/bin/python3"); e != nil {
		t.Skip("no python3 for fixture")
	}
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	sock := filepath.Join(dir, "pcm.sock")
	det := filepath.Join(dir, "detector")
	// Mock detector, strictly synthetic, sends a single valid event 20 frames after reset.
	src := "#!/usr/bin/python3\nimport sys,struct\nprev=None;n=0\nwhile True:\n b=sys.stdin.buffer.read(328)\n if len(b)!=328: break\n ep,seq=struct.unpack('<II',b[:8])\n if ep!=prev:prev=ep;n=0\n n+=1\n if n==20:print('WAKE',ep,seq,flush=True)\n"
	if e := os.WriteFile(det, []byte(src), 0700); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var allowed atomic.Bool
	allowed.Store(true)
	received := make(chan []byte, 1)
	out := make(chan error, 1)
	go func() {
		out <- run(ctx, sock, det, routerHooks{permit: allowed.Load, mic: allowed.Load, dispatch: func(c context.Context, b []byte) error { received <- append([]byte(nil), b...); return nil }})
	}()
	var conn *net.UnixConn
	var e error
	for k := 0; k < 100; k++ {
		conn, e = net.DialUnix("unixgram", nil, &net.UnixAddr{Name: sock, Net: "unixgram"})
		if e == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if conn == nil {
		t.Fatal(e)
	}
	defer conn.Close()
	// First 20 frames = synthetic wake context; next 25 = command; final 80 = silence.
	// Real time pacing prevents the detector input queue from overflowing.
	for seq := uint32(1); seq <= 155; seq++ {
		var b [packetSize]byte
		copy(b[:], "RWK1")
		binary.LittleEndian.PutUint32(b[4:8], 7)
		binary.LittleEndian.PutUint32(b[8:12], seq)
		binary.LittleEndian.PutUint32(b[12:16], 48000)
		level := int16(2)
		if seq > 25 && seq <= 55 {
			level = 1600
		}
		for i := 0; i < 480; i++ {
			binary.LittleEndian.PutUint16(b[16+i*2:], uint16(level))
		}
		if _, e = conn.Write(b[:]); e != nil {
			t.Fatal(e)
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case b := <-received:
		if len(b) < 44 || string(b[:4]) != "RIFF" || binary.LittleEndian.Uint32(b[24:28]) != 16000 {
			t.Fatal("invalid reply")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("detector-to-dispatch failed")
	}
	cancel()
	select {
	case e := <-out:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("router shutdown")
	}
}
