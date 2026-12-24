package esphomeapi

import (
	"bufio"
	"bytes"
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func writeClientFrame(t *testing.T, conn net.Conn, typ uint32, payload []byte) {
	t.Helper()
	if err := WriteFrame(conn, typ, payload); err != nil {
		t.Fatalf("write frame: %v", err)
	}
}

func readServerFrame(t *testing.T, r *bufio.Reader) (uint32, []byte) {
	t.Helper()
	typ, payload, err := ReadFrame(r)
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	return typ, payload
}

func TestFrameRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	want := []byte{1, 2, 3, 4, 5}
	if err := WriteFrame(&buf, 106, want); err != nil {
		t.Fatal(err)
	}
	typ, payload, err := ReadFrame(bufio.NewReader(&buf))
	if err != nil || typ != 106 || !bytes.Equal(payload, want) {
		t.Fatalf("got %d %v %v", typ, payload, err)
	}
}

func TestFrameRejectsBadPreamble(t *testing.T) {
	if _, _, err := ReadFrame(bufio.NewReader(strings.NewReader("\x01\x00"))); err == nil {
		t.Fatal("expected bad preamble error")
	}
}

func TestHelloRequestDecode(t *testing.T) {
	var w Writer
	w.String(1, "Home Assistant")
	w.Uint32(2, 1)
	w.Uint32(3, 12)
	h, err := DecodeHelloRequest(w.Data())
	if err != nil || h.ClientInfo != "Home Assistant" || h.Major != 1 || h.Minor != 12 {
		t.Fatalf("unexpected %+v %v", h, err)
	}
}

func TestServerHandshakeAndVoiceAssistant(t *testing.T) {
	srvConn, cliConn := net.Pipe()
	defer cliConn.Close()
	var subscribed, gotAudio, gotAnnounce bool
	var eventType uint32
	var announceText string
	srv := NewServer(Config{Name: "mini2", FriendlyName: "YaGPT Mini 2", MACAddress: "AA:BB:CC:DD:EE:FF"}, Callbacks{
		OnVoiceAssistantSubscribe: func(s *Session, sub bool, flags uint32) { subscribed = sub && flags == 1 },
		OnVoiceAssistantAudio:     func(s *Session, data []byte, end bool) { gotAudio = string(data) == "tts" && end },
		OnVoiceAssistantEvent:     func(s *Session, ev VoiceAssistantEventResponse) { eventType = ev.EventType },
		OnVoiceAssistantAnnounce: func(s *Session, req VoiceAssistantAnnounceRequest) {
			gotAnnounce = true
			announceText = req.Text
		},
	})
	done := make(chan error, 1)
	go func() { done <- srv.HandleConn(context.Background(), srvConn) }()
	br := bufio.NewReader(cliConn)

	var hw Writer
	hw.String(1, "Home Assistant")
	hw.Uint32(2, 1)
	hw.Uint32(3, 12)
	writeClientFrame(t, cliConn, MsgHelloRequest, hw.Data())
	typ, payload := readServerFrame(t, br)
	if typ != MsgHelloResponse {
		t.Fatalf("expected hello response, got %d", typ)
	}
	fs, err := Fields(payload)
	if err != nil || getUint32(fs, 1) != 1 || getUint32(fs, 2) != APIMinor {
		t.Fatalf("bad hello response %v %v", fs, err)
	}

	writeClientFrame(t, cliConn, MsgPingRequest, nil)
	if typ, _ := readServerFrame(t, br); typ != MsgPingResponse {
		t.Fatalf("expected pong, got %d", typ)
	}

	writeClientFrame(t, cliConn, MsgDeviceInfoRequest, nil)
	typ, payload = readServerFrame(t, br)
	if typ != MsgDeviceInfoResponse {
		t.Fatalf("expected device info, got %d", typ)
	}
	fs, _ = Fields(payload)
	if getString(fs, 2) != "mini2" || getString(fs, 13) != "YaGPT Mini 2" || getString(fs, 3) != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("unexpected device info: %q %q %q", getString(fs, 2), getString(fs, 13), getString(fs, 3))
	}
	if getUint32(fs, 17)&VoiceFeatureAPIAudio == 0 {
		t.Fatalf("voice features missing API audio: %d", getUint32(fs, 17))
	}

	writeClientFrame(t, cliConn, MsgListEntitiesRequest, nil)
	if typ, _ := readServerFrame(t, br); typ != MsgListEntitiesDoneResponse {
		t.Fatalf("expected list entities done, got %d", typ)
	}

	var sw Writer
	sw.Bool(1, true)
	sw.Uint32(2, 1)
	writeClientFrame(t, cliConn, MsgSubscribeVoiceAssistant, sw.Data())

	writeClientFrame(t, cliConn, MsgVoiceAssistantEvent, EncodeVoiceAssistantEvent(VoiceAssistantEventResponse{EventType: VoiceEventSTTEnd, Data: []VoiceAssistantEventData{{Name: "text", Value: "hi"}}}))

	writeClientFrame(t, cliConn, MsgVoiceAssistantAudio, EncodeVoiceAssistantAudio(VoiceAssistantAudio{Data: []byte("tts"), End: true}))

	var aw Writer
	aw.String(2, "hello")
	writeClientFrame(t, cliConn, MsgVoiceAssistantAnnounce, aw.Data())
	typ, payload = readServerFrame(t, br)
	if typ != MsgVoiceAssistantAnnounceFinished {
		t.Fatalf("expected announce finished, got %d", typ)
	}
	afs, _ := Fields(payload)
	if !getBool(afs, 1) {
		t.Fatal("announce should succeed")
	}

	writeClientFrame(t, cliConn, MsgDisconnectRequest, nil)
	if typ, _ := readServerFrame(t, br); typ != MsgDisconnectResponse {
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
	if !subscribed || !gotAudio || eventType != VoiceEventSTTEnd || !gotAnnounce || announceText != "hello" {
		t.Fatalf("callbacks: sub=%v audio=%v event=%d announce=%v %q", subscribed, gotAudio, eventType, gotAnnounce, announceText)
	}
}

func TestServerRejectsMissingHello(t *testing.T) {
	srvConn, cliConn := net.Pipe()
	defer cliConn.Close()
	srv := NewServer(Config{}, Callbacks{})
	done := make(chan error, 1)
	go func() { done <- srv.HandleConn(context.Background(), srvConn) }()
	writeClientFrame(t, cliConn, MsgPingRequest, nil)
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "hello") {
			t.Fatalf("expected hello error, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("server did not reject")
	}
}
