package sendspin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/flynn/noise"
	"github.com/gorilla/websocket"
)

const maxHandshakeBytes = 16384

// DialOptions configures a client-initiated Sendspin connection.
type DialOptions struct {
	ServerAddr string // host:port
	Path       string // default /sendspin
	Identity   Identity
	PSK        []byte // default SentinelPSK
	Suite      string // default SuiteChaChaPoly
}

// Incoming is one decrypted message from the server: either a JSON control
// message (Type != "") or a binary role message (BinaryType, Binary).
type Incoming struct {
	Type       string
	Payload    json.RawMessage
	BinaryType byte
	Binary     []byte
}

// Transport is an encrypted Sendspin WebSocket connection.
type Transport struct {
	ws   *websocket.Conn
	send *noise.CipherState // client -> server
	recv *noise.CipherState // server -> client
	mu   sync.Mutex
	frag *Reassembler
}

// Dial connects to a Sendspin server, performs client/init, server/init and
// the Noise KKpsk2 handshake, and returns an encrypted transport.
func Dial(ctx context.Context, opt DialOptions) (*Transport, error) {
	if strings.TrimSpace(opt.ServerAddr) == "" {
		return nil, errors.New("sendspin: server address is required")
	}
	if opt.Path == "" {
		opt.Path = "/sendspin"
	}
	if opt.Suite == "" {
		opt.Suite = SuiteChaChaPoly
	}
	if opt.Suite != SuiteChaChaPoly {
		return nil, fmt.Errorf("sendspin: unsupported suite %q", opt.Suite)
	}
	if len(opt.PSK) == 0 {
		opt.PSK = SentinelPSK()
	}
	if len(opt.Identity.PrivateKey) != 32 || len(opt.Identity.PublicKey) != 32 {
		return nil, errors.New("sendspin: invalid client identity")
	}

	u := url.URL{Scheme: "ws", Host: opt.ServerAddr, Path: opt.Path}
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second, ReadBufferSize: 64 << 10, WriteBufferSize: 64 << 10}
	ws, resp, err := dialer.DialContext(ctx, u.String(), nil)
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	if err != nil {
		return nil, fmt.Errorf("sendspin: websocket dial: %w", err)
	}
	fail := func(err error) (*Transport, error) {
		_ = ws.Close()
		return nil, err
	}

	initRaw, err := MarshalMessage("client/init", ClientInit{ClientID: opt.Identity.ClientID(), Version: ProtocolVersion, Suite: opt.Suite})
	if err != nil {
		return fail(err)
	}
	if err := ws.WriteMessage(websocket.TextMessage, initRaw); err != nil {
		return fail(err)
	}

	serverInitRaw, err := readTextMessage(ws)
	if err != nil {
		return fail(err)
	}
	typ, payload, err := UnmarshalEnvelope(serverInitRaw)
	if err != nil {
		return fail(err)
	}
	if typ == "server/error" {
		var se ServerError
		_ = json.Unmarshal(payload, &se)
		return fail(fmt.Errorf("sendspin: server error: %s", se.Reason))
	}
	if typ != "server/init" {
		return fail(fmt.Errorf("sendspin: expected server/init, got %q", typ))
	}
	var si ServerInit
	if err := json.Unmarshal(payload, &si); err != nil {
		return fail(err)
	}
	if si.Version != ProtocolVersion {
		return fail(fmt.Errorf("sendspin: unsupported server version %d", si.Version))
	}
	serverPub, err := base64.RawURLEncoding.DecodeString(si.ServerID)
	if err != nil || len(serverPub) != 32 {
		return fail(errors.New("sendspin: invalid server_id"))
	}

	hsFrame, err := readTextMessage(ws)
	if err != nil {
		return fail(err)
	}
	typ, payload, err = UnmarshalEnvelope(hsFrame)
	if err != nil || typ != "noise/handshake" {
		if err == nil {
			err = fmt.Errorf("sendspin: expected noise/handshake, got %q", typ)
		}
		return fail(err)
	}
	var hsMsg NoiseHandshake
	if err := json.Unmarshal(payload, &hsMsg); err != nil {
		return fail(err)
	}
	msg1, err := base64.RawURLEncoding.DecodeString(hsMsg.Data)
	if err != nil {
		return fail(err)
	}

	prologue := append(append([]byte(nil), initRaw...), serverInitRaw...)
	cs := noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashSHA256)
	hs, err := noise.NewHandshakeState(noise.Config{
		CipherSuite:           cs,
		Pattern:               noise.HandshakeKK,
		Initiator:             false,
		Prologue:              prologue,
		PresharedKey:          opt.PSK,
		PresharedKeyPlacement: 2,
		StaticKeypair:         noise.DHKey{Private: opt.Identity.PrivateKey, Public: opt.Identity.PublicKey},
		PeerStatic:            serverPub,
	})
	if err != nil {
		return fail(err)
	}
	if _, _, _, err := hs.ReadMessage(nil, msg1); err != nil {
		return fail(fmt.Errorf("sendspin: noise handshake message 1: %w", err))
	}
	out, cs1, cs2, err := hs.WriteMessage(nil, []byte("{}"))
	if err != nil {
		return fail(fmt.Errorf("sendspin: noise handshake message 2: %w", err))
	}
	hsResp, err := MarshalMessage("noise/handshake", NoiseHandshake{Data: base64.RawURLEncoding.EncodeToString(out)})
	if err != nil {
		return fail(err)
	}
	if err := ws.WriteMessage(websocket.TextMessage, hsResp); err != nil {
		return fail(err)
	}
	// For the Noise responder (client): cs1 decrypts initiator->responder, cs2 encrypts responder->initiator.
	return &Transport{ws: ws, send: cs2, recv: cs1, frag: NewReassembler()}, nil
}

func readTextMessage(ws *websocket.Conn) ([]byte, error) {
	_ = ws.SetReadDeadline(time.Now().Add(15 * time.Second))
	mt, data, err := ws.ReadMessage()
	if err != nil {
		return nil, err
	}
	if mt != websocket.TextMessage || len(data) > maxHandshakeBytes {
		return nil, errors.New("sendspin: expected cleartext text message")
	}
	return data, nil
}

// SendJSON encrypts and sends one JSON control message.
func (t *Transport) SendJSON(msgType string, payload any) error {
	raw, err := MarshalMessage(msgType, payload)
	if err != nil {
		return err
	}
	return t.sendEncrypted(append([]byte{BinaryJSON}, raw...))
}

// SendBinary encrypts and sends one binary role message.
func (t *Transport) SendBinary(msgType byte, body []byte) error {
	if msgType == BinaryJSON || msgType == BinaryFragment {
		return errors.New("sendspin: reserved binary message type")
	}
	return t.sendEncrypted(EncodeBinaryMessage(msgType, body))
}

func (t *Transport) sendEncrypted(plaintext []byte) error {
	ct, err := t.send.Encrypt(nil, nil, plaintext)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.ws.WriteMessage(websocket.BinaryMessage, ct)
}

// Read returns the next decrypted JSON or binary message.
func (t *Transport) Read(ctx context.Context) (Incoming, error) {
	for {
		plaintext, err := t.readEncrypted()
		if err != nil {
			return Incoming{}, err
		}
		if err := ctx.Err(); err != nil {
			return Incoming{}, err
		}
		mt, body, err := DecodeBinaryMessage(plaintext)
		if err != nil {
			return Incoming{}, err
		}
		if mt == BinaryFragment {
			orig, data, complete, err := t.frag.Push(plaintext)
			if err != nil {
				return Incoming{}, err
			}
			if !complete {
				continue
			}
			mt, body = orig, data
		}
		if mt == BinaryJSON {
			typ, payload, err := UnmarshalEnvelope(body)
			if err != nil {
				return Incoming{}, err
			}
			return Incoming{Type: typ, Payload: payload}, nil
		}
		return Incoming{BinaryType: mt, Binary: body}, nil
	}
}

func (t *Transport) readEncrypted() ([]byte, error) {
	mt, data, err := t.ws.ReadMessage()
	if err != nil {
		return nil, err
	}
	if mt != websocket.BinaryMessage {
		return nil, errors.New("sendspin: expected encrypted binary message")
	}
	return t.recv.Decrypt(nil, nil, data)
}

// Close closes the underlying WebSocket connection.
func (t *Transport) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.ws.Close()
}
