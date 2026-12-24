package main

import (
	"encoding/binary"
	"errors"
	"io"
)

const maxAudio = 700000

// At 22.05 kHz mono PCM this allows ~190 s, bounded by the request timeout.
const maxReply = 8 << 20

var errWav = errors.New("invalid or unsupported WAV")

func validWav(b []byte, input bool) error {
	if len(b) < 44 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" || uint64(binary.LittleEndian.Uint32(b[4:8]))+8 != uint64(len(b)) {
		return errWav
	}
	var fmtOK, dataOK bool
	i := 12
	for i+8 <= len(b) {
		kind := string(b[i : i+4])
		n := int64(binary.LittleEndian.Uint32(b[i+4 : i+8]))
		start := i + 8
		if n > int64(len(b)-start) {
			return errWav
		}
		k := int(n)
		if kind == "fmt " {
			if fmtOK || k < 16 {
				return errWav
			}
			p := b[start : start+k]
			rate := binary.LittleEndian.Uint32(p[4:8])
			ch := binary.LittleEndian.Uint16(p[2:4])
			bits := binary.LittleEndian.Uint16(p[14:16])
			if binary.LittleEndian.Uint16(p[:2]) != 1 || ch != 1 || bits != 16 || (input && rate != 16000) || (!input && (rate < 8000 || rate > 48000)) || binary.LittleEndian.Uint16(p[12:14]) != 2 || binary.LittleEndian.Uint32(p[8:12]) != rate*2 {
				return errWav
			}
			fmtOK = true
		}
		if kind == "data" {
			if dataOK || k < 3200 || k%2 != 0 || (input && k > 640000) {
				return errWav
			}
			dataOK = true
		}
		i = start + k + k%2
	}
	if i != len(b) || !fmtOK || !dataOK {
		return errWav
	}
	return nil
}
func readLimited(r io.Reader, n int64) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(r, n+1))
	if e != nil {
		return nil, e
	}
	if int64(len(b)) > n {
		return nil, errors.New("body too large")
	}
	return b, nil
}

// readSized uses the trusted framed HTTP/file length to allocate once. It still
// verifies actual length and caps chunked requests, which have length -1.
func readSized(r io.Reader, size, limit int64) ([]byte, error) {
	if size < 0 {
		return readLimited(r, limit)
	}
	if size > limit {
		return nil, errors.New("body too large")
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, err
	}
	var extra [1]byte
	n, err := io.ReadFull(r, extra[:])
	if n != 0 || err != io.EOF {
		return nil, errors.New("unexpected body length")
	}
	return b, nil
}
