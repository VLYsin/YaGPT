package esphomevoice

import (
	"bufio"
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"yagpt-client/internal/esphomeapi"
)

type closingWriter struct {
	io.Writer
	closing, release chan struct{}
}

func (w closingWriter) Close() error {
	close(w.closing)
	<-w.release
	return nil
}

// An audio backend can call Busy while another goroutine closes playback.
// Waiting for the state mutex from Busy used to invert the two locks.
func TestBusyDuringPlaybackClose(t *testing.T) {
	s := New(&fakeAudio{}, nil)
	w := closingWriter{io.Discard, make(chan struct{}), make(chan struct{})}
	s.playback = w
	stopped := make(chan struct{})
	go func() { s.Stop(); close(stopped) }()
	<-w.closing
	read := make(chan struct{})
	go func() { _ = s.Busy(); close(read) }()
	select {
	case <-read:
	case <-time.After(time.Second):
		t.Error("status blocked by closing audio")
	}
	close(w.release)
	<-stopped
}

func TestIgnoreUnsolicitedPlayback(t *testing.T) {
	a := &fakeAudio{}
	s := New(a, nil)
	owner, other := &esphomeapi.Session{}, &esphomeapi.Session{}
	s.onSubscribe(owner, true, 1)
	s.onAudio(other, []byte("other session"), true)
	s.onAudio(owner, []byte("no pipeline"), true)
	if a.playBuf.Len() != 0 {
		t.Error("unsolicited audio reached playback")
	}
}

func connectTestClient(t *testing.T, s *Satellite) (net.Conn, *bufio.Reader, <-chan struct{}) {
	t.Helper()
	srv, peer := net.Pipe()
	t.Cleanup(func() { _ = peer.Close() })
	_ = peer.SetDeadline(time.Now().Add(4 * time.Second))
	server := esphomeapi.NewServer(esphomeapi.Config{Name: "local"}, s.Callbacks())
	done := make(chan struct{})
	go func() { defer close(done); _ = server.HandleConn(context.Background(), srv) }()
	br := bufio.NewReader(peer)
	var h esphomeapi.Writer
	h.String(1, "local test")
	h.Uint32(2, 1)
	h.Uint32(3, 12)
	writeFrame(t, peer, esphomeapi.MsgHelloRequest, h.Data())
	if typ, _ := readFrame(t, br); typ != esphomeapi.MsgHelloResponse {
		t.Fatal("missing hello")
	}
	var sw esphomeapi.Writer
	sw.Bool(1, true)
	sw.Uint32(2, 1)
	writeFrame(t, peer, esphomeapi.MsgSubscribeVoiceAssistant, sw.Data())
	writeFrame(t, peer, esphomeapi.MsgPingRequest, nil)
	if typ, _ := readFrame(t, br); typ != esphomeapi.MsgPingResponse {
		t.Fatal("subscription barrier")
	}
	return peer, br, done
}

func TestUnsupportedAnnouncementIsRejectedOnce(t *testing.T) {
	s := New(&fakeAudio{}, nil)
	peer, br, _ := connectTestClient(t, s)
	var req esphomeapi.Writer
	req.String(2, "do not play")
	writeFrame(t, peer, esphomeapi.MsgVoiceAssistantAnnounce, req.Data())
	typ, payload := readFrame(t, br)
	if typ != esphomeapi.MsgVoiceAssistantAnnounceFinished || string(payload) != string(esphomeapi.EncodeAnnounceFinished(false)) {
		t.Fatal("unsupported announcement acknowledged as played")
	}
	writeFrame(t, peer, esphomeapi.MsgPingRequest, nil)
	if typ, _ := readFrame(t, br); typ != esphomeapi.MsgPingResponse {
		t.Fatal("duplicate announcement response")
	}
}

func TestDisconnectReleasesSubscriber(t *testing.T) {
	s := New(&fakeAudio{}, nil)
	peer, br, done := connectTestClient(t, s)
	defer s.Stop()
	started := make(chan error, 1)
	go func() { started <- s.Trigger(context.Background(), "test") }()
	if typ, _ := readFrame(t, br); typ != esphomeapi.MsgVoiceAssistantRequest {
		t.Fatal("trigger")
	}
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	if typ, _ := readFrame(t, br); typ != esphomeapi.MsgVoiceAssistantAudio {
		t.Fatal("end of audio")
	}
	_ = peer.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("connection not released")
	}
	if s.Busy() || s.session != nil {
		t.Fatal("pipeline still active after disconnect")
	}
}

func TestCancelReleasesPipeline(t *testing.T) {
	s := New(&fakeAudio{}, nil)
	peer, br, _ := connectTestClient(t, s)
	defer peer.Close()
	defer s.Stop()
	for i := 0; i < 2; i++ {
		ctx, cancel := context.WithCancel(t.Context())
		started := make(chan error, 1)
		go func() { started <- s.Trigger(ctx, "test") }()
		if typ, _ := readFrame(t, br); typ != esphomeapi.MsgVoiceAssistantRequest {
			cancel()
			t.Fatal("missing trigger")
		}
		if err := <-started; err != nil {
			cancel()
			t.Fatal(err)
		}
		if typ, _ := readFrame(t, br); typ != esphomeapi.MsgVoiceAssistantAudio {
			cancel()
			t.Fatal("end of audio")
		}
		other := &esphomeapi.Session{}
		s.onSubscribe(other, true, 1)
		s.onSubscribe(other, false, 0)
		s.onResponse(other, esphomeapi.VoiceAssistantResponse{Error: true})
		s.onEvent(other, esphomeapi.VoiceAssistantEventResponse{EventType: esphomeapi.VoiceEventRunEnd})
		if !s.Busy() {
			cancel()
			t.Fatal("another connection interrupted this pipeline")
		}
		cancel()
		deadline := time.Now().Add(time.Second)
		for s.Busy() && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if s.Busy() {
			t.Fatal("cancelled pipeline still busy")
		}
	}
}

func TestPlaybackDrainsAfterEOF(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("requires sh")
	}
	dst := filepath.Join(t.TempDir(), "received")
	a := CommandAudio{PlaybackCommand: []string{sh, "-c", `cat > "$1"; printf done >> "$1"`, "audio-test", dst}}
	out, err := a.OpenPlayback(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = out.Write([]byte("pcm")); err != nil {
		t.Fatal(err)
	}
	if err = out.Close(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(dst); err != nil || string(data) != "pcmdone" {
		t.Fatal("playback was killed before flushing the last audio")
	}
}
