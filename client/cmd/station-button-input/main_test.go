package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestABI(t *testing.T) {
	for _, bits := range []int{32, 64} {
		var s bytes.Buffer
		for i, v := range []uint32{1, 0, 1, 0} {
			b := make([]byte, bits/4+8)
			binary.LittleEndian.PutUint32(b[bits/8:], uint32(100000*i))
			p := b[bits/4:]
			binary.LittleEndian.PutUint16(p, 1)
			binary.LittleEndian.PutUint16(p[2:], 200)
			binary.LittleEndian.PutUint32(p[4:], v)
			s.Write(b)
		}
		n := 0
		if e := parse(&s, bits, &gesture{key: 200}, func() error { n++; return nil }); e != nil || n != 1 {
			t.Fatal(bits, n, e)
		}
	}
}
func TestInterrupted(t *testing.T) {
	for _, mid := range [][3]int{{1, 200, 2}, {1, 201, 1}, {0, 3, 0}} {
		g := gesture{key: 200}
		g.step(1, 1, 200, 1)
		g.step(80001, 1, 200, 0)
		g.step(90001, uint16(mid[0]), uint16(mid[1]), int32(mid[2]))
		g.step(200001, 1, 200, 1)
		if g.step(260001, 1, 200, 0) {
			t.Fatal(mid)
		}
	}
}
