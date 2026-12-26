package esphomeapi

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

const (
	APIMajor = 1
	APIMinor = 12
)

// Config describes the device served over the ESPHome Native API.
type Config struct {
	Name            string
	FriendlyName    string
	MACAddress      string
	Model           string
	Manufacturer    string
	ESPHomeVersion  string
	CompilationTime string
	ProjectName     string
	ProjectVersion  string
	SuggestedArea   string
	VoiceFeatures   uint32
	// EncryptionKey enables Noise_NNpsk0 encryption when set to 32 bytes.
	EncryptionKey []byte
}

func (c Config) withDefaults() Config {
	if c.Name == "" {
		c.Name = "yagpt-station"
	}
	if c.FriendlyName == "" {
		c.FriendlyName = "YaGPT Station"
	}
	if c.Model == "" {
		c.Model = "Yandex Station Mini 2 (YA00020)"
	}
	if c.Manufacturer == "" {
		c.Manufacturer = "YaGPT"
	}
	if c.ESPHomeVersion == "" {
		c.ESPHomeVersion = "2026.1.0"
	}
	if c.ProjectName == "" {
		c.ProjectName = "yagpt.esphome"
	}
	if c.ProjectVersion == "" {
		c.ProjectVersion = "0.1.0"
	}
	if c.VoiceFeatures == 0 {
		c.VoiceFeatures = VoiceFeatureAssistant | VoiceFeatureAPIAudio
	}
	return c
}

// Callbacks receives decoded client messages. All fields are optional.
type Callbacks struct {
	OnDisconnect              func(*Session)
	OnVoiceAssistantSubscribe func(*Session, bool, uint32)
	OnVoiceAssistantAudio     func(*Session, []byte, bool)
	OnVoiceAssistantResponse  func(*Session, VoiceAssistantResponse)
	OnVoiceAssistantEvent     func(*Session, VoiceAssistantEventResponse)
	OnVoiceAssistantAnnounce  func(*Session, VoiceAssistantAnnounceRequest)
}

// Server accepts ESPHome Native API connections.
type Server struct {
	cfg       Config
	callbacks Callbacks
}

func NewServer(cfg Config, cb Callbacks) *Server {
	return &Server{cfg: cfg.withDefaults(), callbacks: cb}
}

// Serve accepts connections until ctx is cancelled or the listener fails.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go func() { _ = s.HandleConn(ctx, conn) }()
	}
}

// HandleConn serves one ESPHome API client connection.
func (s *Server) HandleConn(ctx context.Context, conn net.Conn) error {
	var sess *Session
	defer func() {
		_ = conn.Close() // Unblock a pending frame write before stopping the subscriber.
		if sess != nil && s.callbacks.OnDisconnect != nil {
			s.callbacks.OnDisconnect(sess)
		}
	}()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()

	var tr frameTransport
	if len(s.cfg.EncryptionKey) > 0 {
		nt, err := acceptNoise(conn, bufio.NewReader(conn), s.cfg)
		if err != nil {
			return err
		}
		tr = nt
	} else {
		tr = &plainTransport{conn: conn, r: bufio.NewReader(conn)}
	}
	sess = &Session{tr: tr, conn: conn}
	helloDone := false
	for {
		typ, payload, err := tr.Recv()
		if err != nil {
			return err
		}
		if !helloDone && typ != MsgHelloRequest {
			return errors.New("esphome api: hello expected")
		}
		switch typ {
		case MsgHelloRequest:
			if helloDone {
				return errors.New("esphome api: duplicate hello")
			}
			h, err := DecodeHelloRequest(payload)
			if err != nil {
				return err
			}
			if h.Major != APIMajor {
				return fmt.Errorf("esphome api: unsupported client major %d", h.Major)
			}
			helloDone = true
			if err := sess.SendRaw(MsgHelloResponse, EncodeHelloResponse(HelloResponse{Major: APIMajor, Minor: APIMinor, ServerInfo: "YaGPT ESPHome API"})); err != nil {
				return err
			}
		case MsgPingRequest:
			if err := sess.SendRaw(MsgPingResponse, nil); err != nil {
				return err
			}
		case MsgDeviceInfoRequest:
			info := EncodeDeviceInfoResponse(DeviceInfo{
				Name:            s.cfg.Name,
				FriendlyName:    s.cfg.FriendlyName,
				MACAddress:      s.cfg.MACAddress,
				Model:           s.cfg.Model,
				Manufacturer:    s.cfg.Manufacturer,
				ESPHomeVersion:  s.cfg.ESPHomeVersion,
				CompilationTime: s.cfg.CompilationTime,
				ProjectName:     s.cfg.ProjectName,
				ProjectVersion:  s.cfg.ProjectVersion,
				SuggestedArea:   s.cfg.SuggestedArea,
				VoiceFeatures:   s.cfg.VoiceFeatures,
				LegacyVoice:     1,
			})
			if err := sess.SendRaw(MsgDeviceInfoResponse, info); err != nil {
				return err
			}
		case MsgListEntitiesRequest:
			if err := sess.SendRaw(MsgListEntitiesDoneResponse, nil); err != nil {
				return err
			}
		case MsgSubscribeVoiceAssistant:
			req, err := DecodeSubscribeVoiceAssistant(payload)
			if err != nil {
				return err
			}
			if s.callbacks.OnVoiceAssistantSubscribe != nil {
				s.callbacks.OnVoiceAssistantSubscribe(sess, req.Subscribe, req.Flags)
			}
		case MsgVoiceAssistantResponse:
			resp, err := DecodeVoiceAssistantResponse(payload)
			if err != nil {
				return err
			}
			if s.callbacks.OnVoiceAssistantResponse != nil {
				s.callbacks.OnVoiceAssistantResponse(sess, resp)
			}
		case MsgVoiceAssistantEvent:
			ev, err := DecodeVoiceAssistantEvent(payload)
			if err != nil {
				return err
			}
			if s.callbacks.OnVoiceAssistantEvent != nil {
				s.callbacks.OnVoiceAssistantEvent(sess, ev)
			}
		case MsgVoiceAssistantAudio:
			audio, err := DecodeVoiceAssistantAudio(payload)
			if err != nil {
				return err
			}
			if s.callbacks.OnVoiceAssistantAudio != nil {
				s.callbacks.OnVoiceAssistantAudio(sess, audio.Data, audio.End)
			}
		case MsgVoiceAssistantAnnounce:
			req, err := DecodeVoiceAssistantAnnounce(payload)
			if err != nil {
				return err
			}
			// A satellite without announcement support must not report success.
			// This is the only acknowledgement for this request.
			handle := s.callbacks.OnVoiceAssistantAnnounce
			if handle != nil {
				handle(sess, req)
			}
			if err := sess.SendAnnounceFinished(handle != nil); err != nil {
				return err
			}
		case MsgDisconnectRequest:
			_ = sess.SendRaw(MsgDisconnectResponse, nil)
			return nil
		default:
			// Unknown or unsupported messages are ignored for forward compatibility.
		}
	}
}

// Session is one connected ESPHome API client.
type Session struct {
	conn net.Conn
	tr   frameTransport
	mu   sync.Mutex
}

// SendRaw writes one frame to the client.
func (s *Session) SendRaw(msgType uint32, payload []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A non-reading peer must not hold the station's audio session forever.
	if err := s.conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	err := s.tr.Send(msgType, payload)
	if err != nil {
		_ = s.conn.Close() // A partially written frame cannot be replayed.
	}
	return err
}

// SendVoiceAssistantRequest asks Home Assistant to start or stop a voice pipeline.
func (s *Session) SendVoiceAssistantRequest(req VoiceAssistantRequest) error {
	return s.SendRaw(MsgVoiceAssistantRequest, EncodeVoiceAssistantRequest(req))
}

// SendVoiceAssistantAudio sends microphone audio (or end=true) to Home Assistant.
func (s *Session) SendVoiceAssistantAudio(data []byte, end bool) error {
	return s.SendRaw(MsgVoiceAssistantAudio, EncodeVoiceAssistantAudio(VoiceAssistantAudio{Data: data, End: end}))
}

// SendVoiceAssistantEvent sends a pipeline event to Home Assistant.
func (s *Session) SendVoiceAssistantEvent(ev VoiceAssistantEventResponse) error {
	return s.SendRaw(MsgVoiceAssistantEvent, EncodeVoiceAssistantEvent(ev))
}

// SendAnnounceFinished acknowledges a VoiceAssistantAnnounceRequest.
func (s *Session) SendAnnounceFinished(success bool) error {
	return s.SendRaw(MsgVoiceAssistantAnnounceFinished, EncodeAnnounceFinished(success))
}

// SetReadDeadline is a helper for tests and callers that enforce timeouts.
func (s *Session) SetReadDeadline(t time.Time) error {
	return s.tr.SetReadDeadline(t)
}
