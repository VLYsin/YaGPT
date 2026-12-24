package esphomeapi

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/flynn/noise"
)

// ESPHome Native API Noise framing constants (see esphome api_frame_helper_noise).
const (
	NoiseFrameIndicator   byte = 0x01
	noiseHeaderSize            = 3
	noiseMaxHandshake          = 128
	noiseMaxMessage            = 65535
	noisePrologue              = "NoiseAPIInit"
	noiseProtocolVersion  byte = 0x01
	handshakeStatusOK     byte = 0x00
	handshakeStatusReject byte = 0x01
)

// ParseEncryptionKey decodes a 32-byte ESPHome API encryption key from base64.
func ParseEncryptionKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		if b, err := enc.DecodeString(s); err == nil && len(b) == 32 {
			return b, nil
		}
	}
	return nil, errors.New("esphome api: encryption key must be base64 of 32 bytes")
}

// frameTransport abstracts plaintext and Noise-encrypted ESPHome API framing.
type frameTransport interface {
	Send(msgType uint32, payload []byte) error
	Recv() (uint32, []byte, error)
	SetReadDeadline(time.Time) error
}

type plainTransport struct {
	conn net.Conn
	r    *bufio.Reader
	mu   sync.Mutex
}

func (t *plainTransport) Send(msgType uint32, payload []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return WriteFrame(t.conn, msgType, payload)
}

func (t *plainTransport) Recv() (uint32, []byte, error) {
	return ReadFrame(t.r)
}

func (t *plainTransport) SetReadDeadline(d time.Time) error {
	return t.conn.SetReadDeadline(d)
}

type noiseTransport struct {
	conn       net.Conn
	r          *bufio.Reader
	send, recv *noise.CipherState
	mu         sync.Mutex
}

func readNoiseFrame(r io.Reader) ([]byte, error) {
	hdr := make([]byte, noiseHeaderSize)
	if _, err := io.ReadFull(r, hdr); err != nil {
		return nil, err
	}
	if hdr[0] != NoiseFrameIndicator {
		return nil, fmt.Errorf("esphome noise: bad indicator 0x%02x", hdr[0])
	}
	n := int(hdr[1])<<8 | int(hdr[2])
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func writeNoiseFrame(w io.Writer, payload []byte) error {
	if len(payload) > 0xffff {
		return fmt.Errorf("esphome noise: frame too large (%d)", len(payload))
	}
	out := make([]byte, noiseHeaderSize+len(payload))
	out[0] = NoiseFrameIndicator
	out[1] = byte(len(payload) >> 8)
	out[2] = byte(len(payload))
	copy(out[noiseHeaderSize:], payload)
	_, err := w.Write(out)
	return err
}

// acceptNoise performs the ESPHome API Noise handshake: empty client hello,
// server hello (proto + name + mac), then Noise_NNpsk0 handshake messages.
// The Home Assistant client is the Noise initiator, the device is responder.
func acceptNoise(conn net.Conn, r *bufio.Reader, cfg Config) (*noiseTransport, error) {
	hello, err := readNoiseFrame(r)
	if err != nil {
		return nil, err
	}
	if len(hello) > noiseMaxHandshake {
		return nil, errors.New("esphome noise: client hello too large")
	}
	prologue := []byte(noisePrologue)
	prologue = append(prologue, byte(len(hello)>>8), byte(len(hello)))
	prologue = append(prologue, hello...)

	mac := cfg.MACAddress
	if mac == "" {
		mac = "00:00:00:00:00:00"
	}
	serverHello := []byte{noiseProtocolVersion}
	serverHello = append(serverHello, cfg.Name...)
	serverHello = append(serverHello, 0)
	serverHello = append(serverHello, mac...)
	serverHello = append(serverHello, 0)
	if err := writeNoiseFrame(conn, serverHello); err != nil {
		return nil, err
	}

	cs := noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashSHA256)
	hs, err := noise.NewHandshakeState(noise.Config{
		CipherSuite:           cs,
		Pattern:               noise.HandshakeNN,
		Initiator:             false,
		Prologue:              prologue,
		PresharedKey:          cfg.EncryptionKey,
		PresharedKeyPlacement: 0,
	})
	if err != nil {
		return nil, err
	}
	frame, err := readNoiseFrame(r)
	if err != nil {
		return nil, err
	}
	if len(frame) == 0 {
		return nil, errors.New("esphome noise: empty handshake message")
	}
	if frame[0] != handshakeStatusOK {
		return nil, errors.New("esphome noise: handshake rejected by client")
	}
	if len(frame) > noiseMaxHandshake+1 {
		return nil, errors.New("esphome noise: handshake message too large")
	}
	if _, _, _, err := hs.ReadMessage(nil, frame[1:]); err != nil {
		_ = writeNoiseFrame(conn, append([]byte{handshakeStatusReject}, []byte("Handshake MAC failure")...))
		return nil, fmt.Errorf("esphome noise: handshake failed: %w", err)
	}
	out, cs1, cs2, err := hs.WriteMessage(nil, nil)
	if err != nil {
		return nil, err
	}
	reply := append([]byte{handshakeStatusOK}, out...)
	if err := writeNoiseFrame(conn, reply); err != nil {
		return nil, err
	}
	// For the responder cs1 decrypts initiator->responder, cs2 encrypts responder->initiator.
	return &noiseTransport{conn: conn, r: r, send: cs2, recv: cs1}, nil
}

func (t *noiseTransport) Send(msgType uint32, payload []byte) error {
	if msgType > 0xffff || len(payload) > 0xffff-4 {
		return fmt.Errorf("esphome noise: message too large for transport")
	}
	pt := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint16(pt[0:2], uint16(msgType))
	binary.BigEndian.PutUint16(pt[2:4], uint16(len(payload)))
	copy(pt[4:], payload)
	ct, err := t.send.Encrypt(nil, nil, pt)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return writeNoiseFrame(t.conn, ct)
}

func (t *noiseTransport) Recv() (uint32, []byte, error) {
	frame, err := readNoiseFrame(t.r)
	if err != nil {
		return 0, nil, err
	}
	if len(frame) > noiseMaxMessage {
		return 0, nil, errors.New("esphome noise: frame too large")
	}
	pt, err := t.recv.Decrypt(nil, nil, frame)
	if err != nil {
		return 0, nil, fmt.Errorf("esphome noise: decrypt failed: %w", err)
	}
	if len(pt) < 4 {
		return 0, nil, errors.New("esphome noise: short data packet")
	}
	msgType := uint32(binary.BigEndian.Uint16(pt[0:2]))
	dataLen := int(binary.BigEndian.Uint16(pt[2:4]))
	if dataLen > len(pt)-4 {
		return 0, nil, errors.New("esphome noise: bad data packet length")
	}
	return msgType, pt[4 : 4+dataLen], nil
}

func (t *noiseTransport) SetReadDeadline(d time.Time) error {
	return t.conn.SetReadDeadline(d)
}
