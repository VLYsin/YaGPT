package sendspin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flynn/noise"
	"github.com/gorilla/websocket"
)

type fakeServer struct {
	t        *testing.T
	psk      []byte
	gotAudio chan AudioChunk
}

func (f *fakeServer) handler(w http.ResponseWriter, r *http.Request) {
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	ws, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	mt, initRaw, err := ws.ReadMessage()
	if err != nil || mt != websocket.TextMessage {
		return
	}
	typ, payload, err := UnmarshalEnvelope(initRaw)
	if err != nil || typ != "client/init" {
		return
	}
	var ci ClientInit
	if json.Unmarshal(payload, &ci) != nil {
		return
	}
	clientPub, err := base64.RawURLEncoding.DecodeString(ci.ClientID)
	if err != nil || len(clientPub) != 32 {
		return
	}
	srvID, err := GenerateIdentity()
	if err != nil {
		return
	}
	srvInitRaw, _ := MarshalMessage("server/init", ServerInit{ServerID: srvID.ClientID(), Version: ProtocolVersion})
	_ = ws.WriteMessage(websocket.TextMessage, srvInitRaw)

	cs := noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashSHA256)
	prologue := append(append([]byte(nil), initRaw...), srvInitRaw...)
	hs, err := noise.NewHandshakeState(noise.Config{
		CipherSuite:           cs,
		Pattern:               noise.HandshakeKK,
		Initiator:             true,
		Prologue:              prologue,
		PresharedKey:          f.psk,
		PresharedKeyPlacement: 2,
		StaticKeypair:         noise.DHKey{Private: srvID.PrivateKey, Public: srvID.PublicKey},
		PeerStatic:            clientPub,
	})
	if err != nil {
		f.t.Errorf("initiator handshake: %v", err)
		return
	}
	inner := fmt.Sprintf(`{"psk_id":"%s","psk_category":"sn"}`, PSKID(f.psk))
	msg1, _, _, err := hs.WriteMessage(nil, []byte(inner))
	if err != nil {
		f.t.Errorf("write msg1: %v", err)
		return
	}
	hsRaw, _ := MarshalMessage("noise/handshake", NoiseHandshake{Data: base64.RawURLEncoding.EncodeToString(msg1)})
	_ = ws.WriteMessage(websocket.TextMessage, hsRaw)

	mt, raw2, err := ws.ReadMessage()
	if err != nil || mt != websocket.TextMessage {
		return
	}
	typ, payload, err = UnmarshalEnvelope(raw2)
	if err != nil || typ != "noise/handshake" {
		return
	}
	var hsMsg NoiseHandshake
	if json.Unmarshal(payload, &hsMsg) != nil {
		return
	}
	msg2, err := base64.RawURLEncoding.DecodeString(hsMsg.Data)
	if err != nil {
		return
	}
	_, csI0, csI1, err := hs.ReadMessage(nil, msg2)
	if err != nil {
		// Wrong PSK or tampered message: close the connection.
		return
	}
	sendJSON := func(mtype string, p any) error {
		raw, err := MarshalMessage(mtype, p)
		if err != nil {
			return err
		}
		ct, err := csI0.Encrypt(nil, nil, append([]byte{BinaryJSON}, raw...))
		if err != nil {
			return err
		}
		return ws.WriteMessage(websocket.BinaryMessage, ct)
	}
	recvJSON := func() (string, []byte, error) {
		mt, data, err := ws.ReadMessage()
		if err != nil || mt != websocket.BinaryMessage {
			return "", nil, fmt.Errorf("read: %v", err)
		}
		pt, err := csI1.Decrypt(nil, nil, data)
		if err != nil {
			return "", nil, err
		}
		bt, body, err := DecodeBinaryMessage(pt)
		if err != nil || bt != BinaryJSON {
			return "", nil, fmt.Errorf("binary type %d", bt)
		}
		return UnmarshalEnvelope(body)
	}
	if sendJSON("server/hello", ServerHello{Name: "Test MA"}) != nil {
		return
	}
	typ, payload, err = recvJSON()
	if err != nil || typ != "client/hello" {
		f.t.Errorf("client/hello: %q %v", typ, err)
		return
	}
	var hello ClientHello
	if json.Unmarshal(payload, &hello) != nil || hello.PlayerSupport == nil || len(hello.PlayerSupport.SupportedFormats) == 0 {
		f.t.Errorf("bad client hello: %+v", hello)
		return
	}
	_ = sendJSON("server/activate", ServerActivate{Activities: []string{"playback"}, ActiveRoles: []string{"player@v1"}})
	typ, payload, err = recvJSON()
	if err != nil || typ != "client/state" {
		f.t.Errorf("client/state: %q %v", typ, err)
		return
	}
	var st ClientState
	if json.Unmarshal(payload, &st) != nil || !st.Available || st.Player == nil {
		f.t.Errorf("bad client state: %+v", st)
		return
	}
	_ = sendJSON("stream/start", StreamStart{ServerTransmitted: time.Now().UnixMicro(), Player: &StreamStartPlayer{Codec: "pcm", SampleRate: 48000, Channels: 2, BitDepth: 16}})
	pcm := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	chunk := MarshalAudioChunk(1234567, 9000, pcm)
	ct, err := csI0.Encrypt(nil, nil, chunk)
	if err != nil {
		f.t.Errorf("encrypt audio: %v", err)
		return
	}
	_ = ws.WriteMessage(websocket.BinaryMessage, ct)
	// Keep the connection open until the client closes it.
	_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		if _, _, err := ws.ReadMessage(); err != nil {
			return
		}
	}
}

func startFakeServer(t *testing.T, psk []byte) (*httptest.Server, *fakeServer) {
	f := &fakeServer{t: t, psk: psk}
	mux := http.NewServeMux()
	mux.HandleFunc("/sendspin", f.handler)
	srv := httptest.NewServer(mux)
	return srv, f
}

func TestClientConnectAndReceivePCM(t *testing.T) {
	srv, _ := startFakeServer(t, SentinelPSK())
	defer srv.Close()
	audioCh := make(chan AudioChunk, 1)
	starts := make(chan AudioFormat, 1)
	c := NewClient(ClientConfig{
		ServerAddr:    strings.TrimPrefix(srv.URL, "http://"),
		IdentityPath:  filepath.Join(t.TempDir(), "identity.json"),
		OnAudio:       func(ch AudioChunk, _ AudioFormat) { audioCh <- ch },
		OnStreamStart: func(f AudioFormat) { starts <- f },
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- c.Run(ctx) }()
	select {
	case f := <-starts:
		if f.Codec != "pcm" || f.SampleRate != 48000 || f.Channels != 2 || f.BitDepth != 16 {
			t.Fatalf("unexpected format %+v", f)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stream/start not received")
	}
	select {
	case ch := <-audioCh:
		if ch.Timestamp != 1234567 || ch.SendAhead != 9000 || !bytes.Equal(ch.Data, []byte{1, 2, 3, 4, 5, 6, 7, 8}) {
			t.Fatalf("unexpected chunk %+v", ch)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("audio chunk not received")
	}
	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("client returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("client did not stop")
	}
}

func TestClientRejectsWrongPSK(t *testing.T) {
	srv, _ := startFakeServer(t, SentinelPSK())
	defer srv.Close()
	wrong := bytes.Repeat([]byte{0x11}, 32)
	c := NewClient(ClientConfig{
		ServerAddr:   strings.TrimPrefix(srv.URL, "http://"),
		IdentityPath: filepath.Join(t.TempDir(), "identity.json"),
		PSK:          wrong,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := c.Run(ctx); err == nil {
		t.Fatal("expected handshake/connection error with wrong PSK")
	}
}
