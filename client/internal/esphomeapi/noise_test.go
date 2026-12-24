package esphomeapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/flynn/noise"
)

type noiseTestClient struct {
	conn       net.Conn
	r          *bufio.Reader
	send, recv *noise.CipherState
}

func newNoiseTestClient(t *testing.T, conn net.Conn, key []byte) *noiseTestClient {
	t.Helper()
	r := bufio.NewReader(conn)
	if err := writeNoiseFrame(conn, nil); err != nil {
		t.Fatal(err)
	}
	hello, err := readNoiseFrame(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(hello) < 3 || hello[0] != 1 || !strings.Contains(string(hello), "mini2") {
		t.Fatalf("bad server hello %v", hello)
	}
	cs := noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashSHA256)
	hs, err := noise.NewHandshakeState(noise.Config{
		CipherSuite:           cs,
		Pattern:               noise.HandshakeNN,
		Initiator:             true,
		Prologue:              append([]byte("NoiseAPIInit"), 0, 0),
		PresharedKey:          key,
		PresharedKeyPlacement: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	msg1, _, _, err := hs.WriteMessage(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeNoiseFrame(conn, append([]byte{0}, msg1...)); err != nil {
		t.Fatal(err)
	}
	reply, err := readNoiseFrame(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(reply) == 0 || reply[0] != 0 {
		t.Fatalf("handshake rejected: %q", reply)
	}
	_, cs1, cs2, err := hs.ReadMessage(nil, reply[1:])
	if err != nil {
		t.Fatalf("read noise message 2: %v", err)
	}
	return &noiseTestClient{conn: conn, r: r, send: cs1, recv: cs2}
}

func (c *noiseTestClient) sendMsg(t *testing.T, typ uint32, payload []byte) {
	t.Helper()
	pt := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint16(pt[0:2], uint16(typ))
	binary.BigEndian.PutUint16(pt[2:4], uint16(len(payload)))
	copy(pt[4:], payload)
	ct, err := c.send.Encrypt(nil, nil, pt)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeNoiseFrame(c.conn, ct); err != nil {
		t.Fatal(err)
	}
}

func (c *noiseTestClient) recvMsg(t *testing.T) (uint32, []byte) {
	t.Helper()
	frame, err := readNoiseFrame(c.r)
	if err != nil {
		t.Fatal(err)
	}
	pt, err := c.recv.Decrypt(nil, nil, frame)
	if err != nil {
		t.Fatal(err)
	}
	if len(pt) < 4 {
		t.Fatalf("short plaintext %d", len(pt))
	}
	n := int(binary.BigEndian.Uint16(pt[2:4]))
	if n > len(pt)-4 {
		t.Fatal("bad data length")
	}
	return uint32(binary.BigEndian.Uint16(pt[0:2])), pt[4 : 4+n]
}

func TestServerNoiseHandshakeAndMessages(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 32)
	srvConn, cliConn := net.Pipe()
	defer cliConn.Close()
	srv := NewServer(Config{Name: "mini2", MACAddress: "AA:BB:CC:DD:EE:FF", EncryptionKey: key}, Callbacks{})
	done := make(chan error, 1)
	go func() { done <- srv.HandleConn(context.Background(), srvConn) }()
	cli := newNoiseTestClient(t, cliConn, key)

	var hw Writer
	hw.String(1, "Home Assistant")
	hw.Uint32(2, 1)
	hw.Uint32(3, 12)
	cli.sendMsg(t, MsgHelloRequest, hw.Data())
	typ, payload := cli.recvMsg(t)
	if typ != MsgHelloResponse {
		t.Fatalf("expected hello response, got %d", typ)
	}
	fs, err := Fields(payload)
	if err != nil || getUint32(fs, 1) != 1 {
		t.Fatalf("bad hello response %v %v", fs, err)
	}

	cli.sendMsg(t, MsgDeviceInfoRequest, nil)
	typ, payload = cli.recvMsg(t)
	if typ != MsgDeviceInfoResponse {
		t.Fatalf("expected device info, got %d", typ)
	}
	fs, _ = Fields(payload)
	if getString(fs, 2) != "mini2" || getString(fs, 3) != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("bad device info %q %q", getString(fs, 2), getString(fs, 3))
	}

	cli.sendMsg(t, MsgPingRequest, nil)
	if typ, _ := cli.recvMsg(t); typ != MsgPingResponse {
		t.Fatalf("expected pong, got %d", typ)
	}

	cli.sendMsg(t, MsgDisconnectRequest, nil)
	if typ, _ := cli.recvMsg(t); typ != MsgDisconnectResponse {
		t.Fatalf("expected disconnect response, got %d", typ)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("server error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("server did not stop")
	}
}

func TestServerNoiseWrongKeyRejected(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 32)
	wrong := bytes.Repeat([]byte{0x43}, 32)
	srvConn, cliConn := net.Pipe()
	defer cliConn.Close()
	_ = cliConn.SetDeadline(time.Now().Add(2 * time.Second))
	srv := NewServer(Config{Name: "mini2", MACAddress: "AA:BB:CC:DD:EE:FF", EncryptionKey: key}, Callbacks{})
	done := make(chan error, 1)
	go func() { done <- srv.HandleConn(context.Background(), srvConn) }()
	r := bufio.NewReader(cliConn)
	if err := writeNoiseFrame(cliConn, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := readNoiseFrame(r); err != nil {
		t.Fatalf("server hello: %v", err)
	}
	cs := noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashSHA256)
	hs, err := noise.NewHandshakeState(noise.Config{CipherSuite: cs, Pattern: noise.HandshakeNN, Initiator: true, Prologue: append([]byte("NoiseAPIInit"), 0, 0), PresharedKey: wrong, PresharedKeyPlacement: 0})
	if err != nil {
		t.Fatal(err)
	}
	msg1, _, _, _ := hs.WriteMessage(nil, nil)
	if err := writeNoiseFrame(cliConn, append([]byte{0}, msg1...)); err != nil {
		t.Fatal(err)
	}
	reject, err := readNoiseFrame(r)
	if err != nil {
		t.Fatalf("expected reject frame: %v", err)
	}
	if len(reject) == 0 || reject[0] != handshakeStatusReject {
		t.Fatalf("expected reject status, got %v", reject)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected handshake error")
		}
	case <-time.After(time.Second):
		t.Fatal("server did not return")
	}
}
