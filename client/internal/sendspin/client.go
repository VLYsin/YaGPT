package sendspin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// DefaultPlayerFormats is the PCM set advertised by our player@v1 role.
func DefaultPlayerFormats() []AudioFormat {
	return []AudioFormat{
		{Codec: "pcm", Channels: 2, SampleRate: 48000, BitDepth: 16},
		{Codec: "pcm", Channels: 2, SampleRate: 44100, BitDepth: 16},
	}
}

// ClientConfig configures the Sendspin player client.
type ClientConfig struct {
	ServerAddr     string
	Path           string
	Name           string
	IdentityPath   string
	PSK            []byte
	DeviceInfo     *DeviceInfo
	Formats        []AudioFormat
	BufferCapacity int
	OnAudio        func(AudioChunk, AudioFormat)
	OnStreamStart  func(AudioFormat)
	OnStreamEnd    func()
	Logf           func(format string, args ...any)
}

// Client is a Sendspin player@v1 client that receives decrypted PCM audio chunks.
type Client struct {
	cfg      ClientConfig
	identity Identity
	tr       *Transport
	mu       sync.Mutex
	format   AudioFormat
	hasFmt   bool
	active   bool
	volume   int
	muted    bool
	offset   atomic.Int64 // estimated server_clock - local_clock, microseconds
}

func NewClient(cfg ClientConfig) *Client {
	if cfg.Path == "" {
		cfg.Path = "/sendspin"
	}
	if cfg.Name == "" {
		cfg.Name = "YaGPT Station"
	}
	if len(cfg.Formats) == 0 {
		cfg.Formats = DefaultPlayerFormats()
	}
	if cfg.BufferCapacity <= 0 {
		cfg.BufferCapacity = 1 << 20
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	return &Client{cfg: cfg, volume: 50}
}

// ServerOffsetMicros returns the estimated server clock minus local clock.
func (c *Client) ServerOffsetMicros() int64 { return c.offset.Load() }

// Run connects, performs the Sendspin handshake and processes messages until
// the context is cancelled or the connection fails.
func (c *Client) Run(ctx context.Context) error {
	id, err := LoadOrCreateIdentity(c.cfg.IdentityPath)
	if err != nil {
		return err
	}
	c.identity = id
	tr, err := Dial(ctx, DialOptions{ServerAddr: c.cfg.ServerAddr, Path: c.cfg.Path, Identity: id, PSK: c.cfg.PSK})
	if err != nil {
		return err
	}
	c.tr = tr
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = tr.Close()
		case <-done:
		}
	}()

	hello := ClientHello{
		Name:                 c.cfg.Name,
		DeviceInfo:           c.cfg.DeviceInfo,
		SupportedRoles:       []string{"player@v1"},
		PlayerSupport:        &PlayerSupport{SupportedFormats: c.cfg.Formats, BufferCapacity: c.cfg.BufferCapacity},
		SupportedPairMethods: map[string]any{},
	}
	if err := tr.SendJSON("client/hello", hello); err != nil {
		return err
	}
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				_ = tr.SendJSON("client/time", ClientTime{ClientTransmitted: time.Now().UnixMicro()})
			}
		}
	}()

	for {
		in, err := tr.Read(ctx)
		if err != nil {
			if ctx.Err() != nil || websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				return nil
			}
			return err
		}
		if in.Type == "" {
			if in.BinaryType != BinaryPlayerAudio {
				continue
			}
			chunk, err := ParseAudioChunk(in.Binary)
			if err != nil {
				return err
			}
			c.mu.Lock()
			format, ok := c.format, c.hasFmt
			c.mu.Unlock()
			if ok && c.cfg.OnAudio != nil {
				c.cfg.OnAudio(chunk, format)
			}
			continue
		}
		switch in.Type {
		case "server/hello":
			var h ServerHello
			_ = json.Unmarshal(in.Payload, &h)
			c.cfg.Logf("sendspin server hello: %q", h.Name)
		case "server/activate":
			var a ServerActivate
			if err := json.Unmarshal(in.Payload, &a); err != nil {
				return err
			}
			active := false
			for _, role := range a.ActiveRoles {
				if role == "player@v1" {
					active = true
				}
			}
			c.mu.Lock()
			c.active = active
			c.mu.Unlock()
			if active {
				if err := c.sendState(); err != nil {
					return err
				}
			}
		case "server/command":
			c.handleCommand(in.Payload)
		case "stream/start":
			var st StreamStart
			if err := json.Unmarshal(in.Payload, &st); err != nil {
				return err
			}
			if st.Player == nil {
				continue
			}
			f := AudioFormat{Codec: st.Player.Codec, Channels: st.Player.Channels, SampleRate: st.Player.SampleRate, BitDepth: st.Player.BitDepth}
			if err := c.validateFormat(f); err != nil {
				return err
			}
			c.mu.Lock()
			c.format, c.hasFmt = f, true
			c.mu.Unlock()
			if c.cfg.OnStreamStart != nil {
				c.cfg.OnStreamStart(f)
			}
		case "stream/clear":
			c.cfg.Logf("sendspin stream clear")
		case "stream/end":
			c.mu.Lock()
			c.hasFmt = false
			c.mu.Unlock()
			if c.cfg.OnStreamEnd != nil {
				c.cfg.OnStreamEnd()
			}
		case "server/time":
			var st ServerTime
			if err := json.Unmarshal(in.Payload, &st); err != nil {
				continue
			}
			now := time.Now().UnixMicro()
			off := ((st.ServerReceived - st.ClientTransmitted) + (st.ServerTransmitted - now)) / 2
			c.offset.Store(off)
		case "server/error":
			var se ServerError
			_ = json.Unmarshal(in.Payload, &se)
			return fmt.Errorf("sendspin: server error: %s", se.Reason)
		}
	}
}

func (c *Client) validateFormat(f AudioFormat) error {
	if f.Codec != "pcm" || f.BitDepth != 16 || (f.Channels != 1 && f.Channels != 2) || (f.SampleRate != 44100 && f.SampleRate != 48000) {
		return fmt.Errorf("sendspin: unsupported stream format %+v", f)
	}
	for _, s := range c.cfg.Formats {
		if s == f {
			return nil
		}
	}
	return fmt.Errorf("sendspin: format %+v was not advertised", f)
}

func (c *Client) sendState() error {
	c.mu.Lock()
	vol, muted := c.volume, c.muted
	c.mu.Unlock()
	st := ClientState{
		Available: true,
		Player: &PlayerState{
			Volume:             &vol,
			Muted:              &muted,
			OutputDelayMS:      0,
			RequiredLeadTimeMS: 0,
			MinBufferMS:        100,
			SupportedCommands:  []string{"volume", "mute"},
		},
	}
	return c.tr.SendJSON("client/state", st)
}

func (c *Client) handleCommand(payload json.RawMessage) {
	var cmd ServerCommand
	if json.Unmarshal(payload, &cmd) != nil || cmd.Player == nil {
		return
	}
	changed := false
	c.mu.Lock()
	switch cmd.Player.Command {
	case "volume":
		if cmd.Player.Volume != nil {
			v := *cmd.Player.Volume
			if v < 0 {
				v = 0
			}
			if v > 100 {
				v = 100
			}
			c.volume, changed = v, c.volume != v
		}
	case "mute":
		if cmd.Player.Muted != nil {
			c.muted, changed = *cmd.Player.Muted, c.muted != *cmd.Player.Muted
		}
	}
	c.mu.Unlock()
	if changed {
		_ = c.sendState()
	}
}

var errNotConnected = errors.New("sendspin: client is not connected")
