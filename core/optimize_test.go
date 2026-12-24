package main

import (
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSizedInput(t *testing.T) {
	for _, tc := range []struct {
		n, cap int64
		ok     bool
	}{{3, 4, true}, {3, 2, false}, {2, 4, false}, {4, 4, false}, {-1, 4, true}, {-1, 2, false}} {
		v, e := readSized(strings.NewReader("abc"), tc.n, tc.cap)
		if (e == nil) != tc.ok || tc.ok && string(v) != "abc" {
			t.Fatal(tc, v, e)
		}
	}
}

type monitorBody struct{ hits int }

func (m *monitorBody) Read([]byte) (int, error) { m.hits++; return 0, io.EOF }
func TestBusyDoesNotBufferAudio(t *testing.T) {
	c := testCore(t)
	c.busy <- struct{}{}
	defer func() { <-c.busy }()
	h := c.handler()
	for _, path := range []string{"/v1/voice"} {
		b := new(monitorBody)
		r := httptest.NewRequest(http.MethodPost, path, b)
		r.Header.Set("Authorization", "Bearer "+c.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 429 || b.hits != 0 {
			t.Fatal(w.Code, b.hits)
		}
	}
}

func TestWavRejectsTrailingGarbage(t *testing.T) {
	b := make([]byte, 44+3200)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], 16000)
	binary.LittleEndian.PutUint32(b[28:], 32000)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], 3200)
	if e := validWav(b, true); e != nil {
		t.Fatal(e)
	}
	for _, tail := range [][]byte{{1}, {1, 2, 3, 4, 5, 6, 7}, []byte("JUNK\x01\x00\x00\x00x")} {
		data := append(append([]byte(nil), b...), tail...)
		binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
		if validWav(data, true) == nil {
			t.Fatalf("accepted trailing bytes: %x", tail)
		}
	}
}
