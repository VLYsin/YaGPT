package esphomevoice

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"yagpt-client/internal/esphomeapi"
)

type nopWriteCloser struct{ *bytes.Buffer }

func (nopWriteCloser) Close() error { return nil }

type fakeAudio struct {
	mu         sync.Mutex
	capture    []byte
	capClosed  bool
	playBuf    bytes.Buffer
	playClosed bool
}

type trackReader struct {
	r      *bytes.Reader
	parent *fakeAudio
}

func (t *trackReader) Read(p []byte) (int, error) { return t.r.Read(p) }
func (t *trackReader) Close() error {
	t.parent.mu.Lock()
	t.parent.capClosed = true
	t.parent.mu.Unlock()
	return nil
}

type trackWriter struct {
	parent *fakeAudio
}

func (t *trackWriter) Write(p []byte) (int, error) {
	t.parent.mu.Lock()
	defer t.parent.mu.Unlock()
	return t.parent.playBuf.Write(p)
}

func (t *trackWriter) Close() error {
	t.parent.mu.Lock()
	t.parent.playClosed = true
	t.parent.mu.Unlock()
	return nil
}

func (a *fakeAudio) OpenCapture(context.Context) (io.ReadCloser, error) {
	return &trackReader{r: bytes.NewReader(a.capture), parent: a}, nil
}

func (a *fakeAudio) OpenPlayback(context.Context) (io.WriteCloser, error) {
	return &trackWriter{parent: a}, nil
}

func TestSatellitePipeline(t *testing.T) {
	audio := &fakeAudio{capture: bytes.Repeat([]byte{7}, 2048)}
	sat := New(audio, t.Logf)
	srv := esphomeapi.NewServer(esphomeapi.Config{Name: "mini2"}, sat.Callbacks())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Serve(ctx, ln) }()
	cliConn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer cliConn.Close()
	br := bufio.NewReader(cliConn)

	var hw esphomeapi.Writer
	hw.String(1, "Home Assistant")
	hw.Uint32(2, 1)
	hw.Uint32(3, 12)
	writeFrame(t, cliConn, esphomeapi.MsgHelloRequest, hw.Data())
	if typ, _ := readFrame(t, br); typ != esphomeapi.MsgHelloResponse {
		t.Fatalf("hello response expected, got %d", typ)
	}
	var sw esphomeapi.Writer
	sw.Bool(1, true)
	sw.Uint32(2, 1)
	writeFrame(t, cliConn, esphomeapi.MsgSubscribeVoiceAssistant, sw.Data())

	var trigErr error
	for i := 0; i < 50; i++ {
		trigErr = sat.Trigger(context.Background(), "test wake")
		if trigErr == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if trigErr != nil {
		t.Fatalf("trigger: %v", trigErr)
	}
	typ, payload := readFrame(t, br)
	if typ != esphomeapi.MsgVoiceAssistantRequest {
		t.Fatalf("expected voice assistant request, got %d", typ)
	}
	fs, err := esphomeapi.Fields(payload)
	if err != nil {
		t.Fatal(err)
	}
	var start bool
	var conv string
	for _, f := range fs {
		if f.Num == 1 && f.Varint == 1 {
			start = true
		}
		if f.Num == 2 {
			conv = string(f.Bytes)
		}
	}
	if !start || conv == "" {
		t.Fatalf("bad request start=%v conv=%q", start, conv)
	}

	var mic bytes.Buffer
	for {
		typ, payload = readFrame(t, br)
		if typ != esphomeapi.MsgVoiceAssistantAudio {
			t.Fatalf("expected audio, got %d", typ)
		}
		a, err := esphomeapi.DecodeVoiceAssistantAudio(payload)
		if err != nil {
			t.Fatal(err)
		}
		mic.Write(a.Data)
		if a.End {
			break
		}
	}
	if !bytes.Equal(mic.Bytes(), audio.capture) {
		t.Fatalf("captured audio mismatch: %d bytes", mic.Len())
	}

	// Home Assistant ends listening by VAD, then streams TTS audio.
	writeFrame(t, cliConn, esphomeapi.MsgVoiceAssistantEvent, esphomeapi.EncodeVoiceAssistantEvent(esphomeapi.VoiceAssistantEventResponse{EventType: esphomeapi.VoiceEventSTTVADEnd}))
	writeFrame(t, cliConn, esphomeapi.MsgVoiceAssistantEvent, esphomeapi.EncodeVoiceAssistantEvent(esphomeapi.VoiceAssistantEventResponse{EventType: esphomeapi.VoiceEventTTSStart}))
	writeFrame(t, cliConn, esphomeapi.MsgVoiceAssistantAudio, esphomeapi.EncodeVoiceAssistantAudio(esphomeapi.VoiceAssistantAudio{Data: []byte("ttsdata")}))
	writeFrame(t, cliConn, esphomeapi.MsgVoiceAssistantEvent, esphomeapi.EncodeVoiceAssistantEvent(esphomeapi.VoiceAssistantEventResponse{EventType: esphomeapi.VoiceEventTTSEnd}))
	writeFrame(t, cliConn, esphomeapi.MsgVoiceAssistantEvent, esphomeapi.EncodeVoiceAssistantEvent(esphomeapi.VoiceAssistantEventResponse{EventType: esphomeapi.VoiceEventRunEnd}))

	deadline := time.Now().Add(time.Second)
	for {
		audio.mu.Lock()
		got := audio.playBuf.String()
		closed := audio.playClosed
		busy := sat.Busy()
		audio.mu.Unlock()
		if got == "ttsdata" && closed && !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("tts not finished: data=%q closed=%v busy=%v", got, closed, busy)
		}
		time.Sleep(10 * time.Millisecond)
	}
	writeFrame(t, cliConn, esphomeapi.MsgDisconnectRequest, nil)
	sat.Stop()
}

func TestParseCommand(t *testing.T) {
	got := ParseCommand("arecord -q -D default -t raw")
	if len(got) != 6 || got[0] != "arecord" || got[3] != "default" {
		t.Fatalf("unexpected argv %v", got)
	}
	if len(ParseCommand("   ")) != 0 {
		t.Fatal("empty command should produce empty argv")
	}
}

func writeFrame(t *testing.T, conn net.Conn, typ uint32, payload []byte) {
	t.Helper()
	if err := esphomeapi.WriteFrame(conn, typ, payload); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func readFrame(t *testing.T, r *bufio.Reader) (uint32, []byte) {
	t.Helper()
	_ = r
	typ, payload, err := esphomeapi.ReadFrame(r)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return typ, payload
}

var _ = strings.Contains
