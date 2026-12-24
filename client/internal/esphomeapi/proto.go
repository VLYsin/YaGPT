package esphomeapi

import "encoding/binary"

const (
	wireVarint  = 0
	wireFixed64 = 1
	wireBytes   = 2
	wireFixed32 = 5
)

func appendVarint(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

func appendTag(b []byte, field, wire uint32) []byte {
	return appendVarint(b, (uint64(field)<<3)|uint64(wire))
}

// Writer encodes proto3 fields as raw protobuf wire bytes.
type Writer struct{ buf []byte }

func (w *Writer) Data() []byte { return w.buf }

func (w *Writer) Uint32(field uint32, v uint32) {
	if v == 0 {
		return
	}
	w.buf = appendTag(w.buf, field, wireVarint)
	w.buf = appendVarint(w.buf, uint64(v))
}

func (w *Writer) Bool(field uint32, v bool) {
	if !v {
		return
	}
	w.Uint32(field, 1)
}

func (w *Writer) String(field uint32, s string) {
	if s == "" {
		return
	}
	w.Bytes(field, []byte(s))
}

func (w *Writer) Bytes(field uint32, b []byte) {
	if len(b) == 0 {
		return
	}
	w.buf = appendTag(w.buf, field, wireBytes)
	w.buf = appendVarint(w.buf, uint64(len(b)))
	w.buf = append(w.buf, b...)
}

func (w *Writer) Message(field uint32, msg []byte) {
	w.buf = appendTag(w.buf, field, wireBytes)
	w.buf = appendVarint(w.buf, uint64(len(msg)))
	w.buf = append(w.buf, msg...)
}

// Field is one decoded protobuf field.
type Field struct {
	Num    uint32
	Wire   uint32
	Varint uint64
	Bytes  []byte
}

// Fields decodes a protobuf message into raw fields.
func Fields(b []byte) ([]Field, error) {
	var out []Field
	for len(b) > 0 {
		tag, n := binary.Uvarint(b)
		if n <= 0 {
			return nil, errBadProto
		}
		b = b[n:]
		f := Field{Num: uint32(tag >> 3), Wire: uint32(tag & 7)}
		switch f.Wire {
		case wireVarint:
			v, m := binary.Uvarint(b)
			if m <= 0 {
				return nil, errBadProto
			}
			f.Varint = v
			b = b[m:]
		case wireBytes:
			l, m := binary.Uvarint(b)
			if m <= 0 || l > uint64(len(b)-m) {
				return nil, errBadProto
			}
			f.Bytes = b[m : m+int(l)]
			b = b[m+int(l):]
		case wireFixed64:
			if len(b) < 8 {
				return nil, errBadProto
			}
			f.Bytes = b[:8]
			b = b[8:]
		case wireFixed32:
			if len(b) < 4 {
				return nil, errBadProto
			}
			f.Bytes = b[:4]
			b = b[4:]
		default:
			return nil, errBadProto
		}
		out = append(out, f)
	}
	return out, nil
}

func getString(fs []Field, num uint32) string {
	for _, f := range fs {
		if f.Num == num && f.Wire == wireBytes {
			return string(f.Bytes)
		}
	}
	return ""
}

func getUint32(fs []Field, num uint32) uint32 {
	for _, f := range fs {
		if f.Num == num && f.Wire == wireVarint {
			return uint32(f.Varint)
		}
	}
	return 0
}

func getBool(fs []Field, num uint32) bool { return getUint32(fs, num) != 0 }

func getBytes(fs []Field, num uint32) []byte {
	for _, f := range fs {
		if f.Num == num && f.Wire == wireBytes {
			return f.Bytes
		}
	}
	return nil
}

var errBadProto = &protoError{"esphome proto: malformed message"}

type protoError struct{ s string }

func (e *protoError) Error() string { return e.s }
