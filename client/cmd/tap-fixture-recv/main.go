// Test-only synthetic fixture verifier. It never opens a physical PCM or network.
package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"time"
)

func main() {
	path := flag.String("socket", "", "private fixture socket")
	mode := flag.String("mode", "read", "read|stall|dies|none")
	flag.Parse()
	if *path == "" {
		log.Fatal("socket required")
	}
	c, e := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: *path, Net: "unixgram"})
	if e != nil {
		log.Fatal(e)
	}
	defer c.Close()
	defer os.Remove(*path)
	os.Chmod(*path, 0600)
	if *mode == "stall" {
		time.Sleep(500 * time.Millisecond)
	}
	c.SetReadDeadline(time.Now().Add(1400 * time.Millisecond))
	var b [977]byte
	count := 0
	var sid, last uint32
	for {
		n, e := c.Read(b[:])
		if e != nil {
			break
		}
		if n != 976 || string(b[:4]) != "RWK1" || binary.LittleEndian.Uint32(b[12:16]) != 48000 {
			log.Fatal("invalid packet")
		}
		seq := binary.LittleEndian.Uint32(b[8:12])
		stream := binary.LittleEndian.Uint32(b[4:8])
		if count > 0 && (stream != sid || seq <= last) {
			log.Fatal("sequence regression")
		}
		sid = stream
		last = seq
		for i := 0; i < 480; i++ {
			want := uint16((uint64(seq)*480 + uint64(i)) % 32101)
			if binary.LittleEndian.Uint16(b[16+i*2:]) != want {
				log.Fatal("tap payload mismatch")
			}
		}
		count++
		if *mode == "dies" {
			break
		}
	}
	if *mode == "none" {
		if count != 0 {
			log.Fatal("mute leaked audio")
		}
	} else if *mode == "stall" {
		if count <= 0 || count >= 100 {
			log.Fatal("expected saturated queue drops")
		}
	} else if count <= 0 {
		log.Fatal("no tap packets")
	}
	fmt.Printf("receiver %s PASS packets=%d\n", *mode, count)
}
