package sendspin

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// AudioChunk is one decoded player audio chunk (binary type 4).
type AudioChunk struct {
	Timestamp int64  // server clock, microseconds
	SendAhead uint32 // microseconds from transmit to Timestamp
	Data      []byte // encoded audio
}

const audioChunkHeaderSize = 12 // timestamp(8) + send_ahead(4), excluding type byte

// EncodeBinaryMessage prepends the binary message type byte to the payload.
func EncodeBinaryMessage(msgType byte, body []byte) []byte {
	out := make([]byte, 1+len(body))
	out[0] = msgType
	copy(out[1:], body)
	return out
}

// DecodeBinaryMessage splits a decrypted binary message into type and body.
func DecodeBinaryMessage(plaintext []byte) (byte, []byte, error) {
	if len(plaintext) == 0 {
		return 0, nil, errors.New("sendspin: empty binary message")
	}
	return plaintext[0], plaintext[1:], nil
}

// ParseAudioChunk decodes the body (without the type byte) of a player audio chunk.
// Per the spec the full message is: type=4, timestamp int64 BE (bytes 1-8),
// send_ahead uint32 BE (bytes 9-12), then encoded audio.
func ParseAudioChunk(body []byte) (AudioChunk, error) {
	if len(body) < audioChunkHeaderSize {
		return AudioChunk{}, fmt.Errorf("sendspin: audio chunk too short (%d bytes)", len(body)+1)
	}
	return AudioChunk{
		Timestamp: int64(binary.BigEndian.Uint64(body[0:8])),
		SendAhead: binary.BigEndian.Uint32(body[8:12]),
		Data:      body[12:],
	}, nil
}

// MarshalAudioChunk builds a player audio chunk including the type byte.
func MarshalAudioChunk(timestamp int64, sendAhead uint32, data []byte) []byte {
	out := make([]byte, 1+audioChunkHeaderSize+len(data))
	out[0] = BinaryPlayerAudio
	binary.BigEndian.PutUint64(out[1:9], uint64(timestamp))
	binary.BigEndian.PutUint32(out[9:13], sendAhead)
	copy(out[13:], data)
	return out
}

const (
	fragmentFirst uint8 = 1 << 1
	fragmentLast  uint8 = 1 << 0
)

// Reassembler decodes binary messages and reassembles fragmented messages
// (type 1) per the Sendspin fragmentation rules. One reassembler handles one
// direction of a connection.
type Reassembler struct {
	active   bool
	origType byte
	buf      []byte
	max      int
}

// NewReassembler returns a reassembler with a default 16 MiB message limit.
func NewReassembler() *Reassembler { return &Reassembler{max: 16 << 20} }

// Push processes one decrypted binary message. It returns complete=true with the
// message type and body when a full message is available.
func (r *Reassembler) Push(plaintext []byte) (msgType byte, body []byte, complete bool, err error) {
	typ, data, err := DecodeBinaryMessage(plaintext)
	if err != nil {
		return 0, nil, false, err
	}
	if typ != BinaryFragment {
		if r.active {
			return 0, nil, false, errors.New("sendspin: non-fragment message while fragment in flight")
		}
		return typ, data, true, nil
	}
	if len(data) < 1 {
		return 0, nil, false, errors.New("sendspin: fragment missing flags")
	}
	flags := data[0]
	if flags&^byte(fragmentFirst|fragmentLast) != 0 {
		return 0, nil, false, errors.New("sendspin: reserved fragment flag bits set")
	}
	first := flags&fragmentFirst != 0
	last := flags&fragmentLast != 0
	payload := data[1:]
	if first {
		if r.active {
			return 0, nil, false, errors.New("sendspin: first fragment while fragment in flight")
		}
		if len(payload) < 1 {
			return 0, nil, false, errors.New("sendspin: first fragment missing original type")
		}
		r.origType = payload[0]
		if r.origType == BinaryFragment {
			return 0, nil, false, errors.New("sendspin: original type cannot be fragment")
		}
		if len(payload) < 2 {
			return 0, nil, false, errors.New("sendspin: empty first fragment payload")
		}
		r.buf = append(r.buf[:0], payload[1:]...)
		r.active = true
	} else {
		if !r.active {
			return 0, nil, false, errors.New("sendspin: non-first fragment with none in flight")
		}
		r.buf = append(r.buf, payload...)
	}
	if r.max > 0 && len(r.buf) > r.max {
		r.reset()
		return 0, nil, false, errors.New("sendspin: fragmented message too large")
	}
	if !last {
		return 0, nil, false, nil
	}
	typ, body = r.origType, append([]byte(nil), r.buf...)
	r.reset()
	return typ, body, true, nil
}

func (r *Reassembler) reset() {
	r.active = false
	r.origType = 0
	r.buf = r.buf[:0]
}
