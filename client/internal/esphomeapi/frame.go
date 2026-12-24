// Package esphomeapi implements a minimal ESPHome Native API server for
// Home Assistant voice pipelines. It uses the plaintext framing and a
// hand-written protobuf wire codec (no external dependencies).
package esphomeapi

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	FramePreamble = 0x00
	MaxFrameSize  = 16 << 20
)

var (
	ErrBadPreamble = errors.New("esphome frame: bad preamble")
	ErrFrameTooBig = errors.New("esphome frame: too large")
)

// WriteFrame writes one ESPHome native API frame: 0x00, length varint,
// message type varint, payload. The length covers type + payload.
func WriteFrame(w io.Writer, msgType uint32, payload []byte) error {
	body := appendVarint(nil, uint64(msgType))
	body = append(body, payload...)
	out := []byte{FramePreamble}
	out = appendVarint(out, uint64(len(body)))
	out = append(out, body...)
	_, err := w.Write(out)
	return err
}

// ReadFrame reads one ESPHome native API frame.
func ReadFrame(r *bufio.Reader) (uint32, []byte, error) {
	b, err := r.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	if b != FramePreamble {
		return 0, nil, fmt.Errorf("%w: 0x%02x", ErrBadPreamble, b)
	}
	length, err := binary.ReadUvarint(r)
	if err != nil {
		return 0, nil, err
	}
	if length > MaxFrameSize {
		return 0, nil, ErrFrameTooBig
	}
	buf := make([]byte, int(length))
	if _, err := io.ReadFull(r, buf); err != nil {
		return 0, nil, err
	}
	typ, n := binary.Uvarint(buf)
	if n <= 0 {
		return 0, nil, errors.New("esphome frame: bad message type")
	}
	return uint32(typ), buf[n:], nil
}
