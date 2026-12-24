package sendspin

import (
	"encoding/json"
	"errors"
	"fmt"
)

// Binary message types defined by the specification.
const (
	BinaryJSON        byte = 0
	BinaryFragment    byte = 1
	BinaryPlayerAudio byte = 4
)

// Envelope is the common JSON message frame: {"type":"...","payload":{...}}.
type Envelope struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

// MarshalMessage encodes a typed JSON message.
func MarshalMessage(msgType string, payload any) ([]byte, error) {
	if payload == nil {
		payload = struct{}{}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || raw[0] != '{' {
		return nil, errors.New("sendspin: payload must be a JSON object")
	}
	return json.Marshal(Envelope{Type: msgType, Payload: raw})
}

// UnmarshalEnvelope validates and splits an incoming JSON message.
func UnmarshalEnvelope(data []byte) (string, json.RawMessage, error) {
	var env Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return "", nil, err
	}
	if env.Type == "" {
		return "", nil, errors.New("sendspin: missing message type")
	}
	if len(env.Payload) == 0 || env.Payload[0] != '{' {
		return "", nil, fmt.Errorf("sendspin: %s payload must be an object", env.Type)
	}
	return env.Type, env.Payload, nil
}

type ClientInit struct {
	ClientID string `json:"client_id"`
	Version  int    `json:"version"`
	Suite    string `json:"suite"`
}

type ServerInit struct {
	ServerID string `json:"server_id"`
	Version  int    `json:"version"`
}

type NoiseHandshake struct {
	Data string `json:"data"`
}

type ServerError struct {
	Reason string `json:"reason"`
}

type ServerHello struct {
	Name      string   `json:"name"`
	Languages []string `json:"languages,omitempty"`
}

type DeviceInfo struct {
	ProductName     string `json:"product_name,omitempty"`
	Manufacturer    string `json:"manufacturer,omitempty"`
	SoftwareVersion string `json:"software_version,omitempty"`
	MACAddress      string `json:"mac_address,omitempty"`
}

type AudioFormat struct {
	Codec      string `json:"codec"`
	Channels   int    `json:"channels"`
	SampleRate int    `json:"sample_rate"`
	BitDepth   int    `json:"bit_depth"`
}

type PlayerSupport struct {
	SupportedFormats []AudioFormat `json:"supported_formats"`
	BufferCapacity   int           `json:"buffer_capacity"`
}

type ClientHello struct {
	Name                 string         `json:"name"`
	DeviceInfo           *DeviceInfo    `json:"device_info,omitempty"`
	SupportedRoles       []string       `json:"supported_roles"`
	PlayerSupport        *PlayerSupport `json:"player@v1_support,omitempty"`
	SupportedPairMethods map[string]any `json:"supported_pair_methods"`
}

type ServerActivate struct {
	Activities  []string `json:"activities"`
	ActiveRoles []string `json:"active_roles,omitempty"`
}

type ClientState struct {
	Available bool               `json:"available"`
	Client    *ClientStateClient `json:"client,omitempty"`
	Player    *PlayerState       `json:"player,omitempty"`
}

type ClientStateClient struct {
	SupportedCommands []string `json:"supported_commands"`
	Name              string   `json:"name,omitempty"`
}

type PlayerState struct {
	Volume             *int         `json:"volume,omitempty"`
	Muted              *bool        `json:"muted,omitempty"`
	OutputDelayMS      int          `json:"output_delay_ms"`
	RequiredLeadTimeMS int          `json:"required_lead_time_ms"`
	MinBufferMS        int          `json:"min_buffer_ms"`
	SupportedCommands  []string     `json:"supported_commands"`
	Format             *AudioFormat `json:"format,omitempty"`
}

type ServerCommand struct {
	Player *PlayerCommand `json:"player,omitempty"`
}

type PlayerCommand struct {
	Command string `json:"command"`
	Volume  *int   `json:"volume,omitempty"`
	Muted   *bool  `json:"muted,omitempty"`
}

type StreamStart struct {
	ServerTransmitted int64              `json:"server_transmitted"`
	Player            *StreamStartPlayer `json:"player,omitempty"`
}

type StreamStartPlayer struct {
	Codec       string `json:"codec"`
	SampleRate  int    `json:"sample_rate"`
	Channels    int    `json:"channels"`
	BitDepth    int    `json:"bit_depth"`
	CodecHeader string `json:"codec_header,omitempty"`
}

type StreamClear struct {
	ServerTransmitted int64    `json:"server_transmitted"`
	FromTimestamp     *int64   `json:"from_timestamp,omitempty"`
	Roles             []string `json:"roles,omitempty"`
}

type StreamEnd struct {
	Roles []string `json:"roles,omitempty"`
}

type ClientTime struct {
	ClientTransmitted int64 `json:"client_transmitted"`
}

type ServerTime struct {
	ClientTransmitted int64 `json:"client_transmitted"`
	ServerReceived    int64 `json:"server_received"`
	ServerTransmitted int64 `json:"server_transmitted"`
}

type ClientGoodbye struct {
	Reason string `json:"reason"`
}
