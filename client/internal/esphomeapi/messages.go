package esphomeapi

// ESPHome Native API message type IDs (api.proto).
const (
	MsgHelloRequest                   uint32 = 1
	MsgHelloResponse                  uint32 = 2
	MsgDisconnectRequest              uint32 = 5
	MsgDisconnectResponse             uint32 = 6
	MsgPingRequest                    uint32 = 7
	MsgPingResponse                   uint32 = 8
	MsgDeviceInfoRequest              uint32 = 9
	MsgDeviceInfoResponse             uint32 = 10
	MsgListEntitiesRequest            uint32 = 11
	MsgListEntitiesDoneResponse       uint32 = 19
	MsgSubscribeStatesRequest         uint32 = 20
	MsgSubscribeVoiceAssistant        uint32 = 89
	MsgVoiceAssistantRequest          uint32 = 90
	MsgVoiceAssistantResponse         uint32 = 91
	MsgVoiceAssistantEvent            uint32 = 92
	MsgVoiceAssistantAudio            uint32 = 106
	MsgVoiceAssistantAnnounce         uint32 = 119
	MsgVoiceAssistantAnnounceFinished uint32 = 120
)

// Device info voice-assistant feature bits.
const (
	VoiceFeatureAssistant         uint32 = 1
	VoiceFeatureAPIAudio          uint32 = 4
	VoiceFeatureTimers            uint32 = 8
	VoiceFeatureAnnounce          uint32 = 16
	VoiceFeatureStartConversation uint32 = 32
)

// VoiceAssistantEvent values.
const (
	VoiceEventError        uint32 = 0
	VoiceEventRunStart     uint32 = 1
	VoiceEventRunEnd       uint32 = 2
	VoiceEventSTTStart     uint32 = 3
	VoiceEventSTTEnd       uint32 = 4
	VoiceEventIntentStart  uint32 = 5
	VoiceEventIntentEnd    uint32 = 6
	VoiceEventTTSStart     uint32 = 7
	VoiceEventTTSEnd       uint32 = 8
	VoiceEventSTTVADStart  uint32 = 11
	VoiceEventSTTVADEnd    uint32 = 12
	VoiceEventTTSStreamBeg uint32 = 98
	VoiceEventTTSStreamEnd uint32 = 99
)

type HelloRequest struct {
	ClientInfo string
	Major      uint32
	Minor      uint32
}

func DecodeHelloRequest(b []byte) (HelloRequest, error) {
	fs, err := Fields(b)
	if err != nil {
		return HelloRequest{}, err
	}
	return HelloRequest{ClientInfo: getString(fs, 1), Major: getUint32(fs, 2), Minor: getUint32(fs, 3)}, nil
}

type HelloResponse struct {
	Major      uint32
	Minor      uint32
	ServerInfo string
}

func EncodeHelloResponse(m HelloResponse) []byte {
	var w Writer
	w.Uint32(1, m.Major)
	w.Uint32(2, m.Minor)
	w.String(3, m.ServerInfo)
	return w.Data()
}

type DeviceInfo struct {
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
	LegacyVoice     uint32
}

func EncodeDeviceInfoResponse(d DeviceInfo) []byte {
	var w Writer
	w.Bool(1, false)
	w.String(2, d.Name)
	w.String(3, d.MACAddress)
	w.String(4, d.ESPHomeVersion)
	w.String(5, d.CompilationTime)
	w.String(6, d.Model)
	w.String(8, d.ProjectName)
	w.String(9, d.ProjectVersion)
	w.String(12, d.Manufacturer)
	w.String(13, d.FriendlyName)
	w.Uint32(14, d.LegacyVoice)
	w.String(16, d.SuggestedArea)
	w.Uint32(17, d.VoiceFeatures)
	w.Bool(19, false)
	return w.Data()
}

type SubscribeVoiceAssistantRequest struct {
	Subscribe bool
	Flags     uint32
}

func DecodeSubscribeVoiceAssistant(b []byte) (SubscribeVoiceAssistantRequest, error) {
	fs, err := Fields(b)
	if err != nil {
		return SubscribeVoiceAssistantRequest{}, err
	}
	return SubscribeVoiceAssistantRequest{Subscribe: getBool(fs, 1), Flags: getUint32(fs, 2)}, nil
}

type VoiceAssistantRequest struct {
	Start          bool
	ConversationID string
	Flags          uint32
	WakeWordPhrase string
}

func EncodeVoiceAssistantRequest(m VoiceAssistantRequest) []byte {
	var w Writer
	w.Bool(1, m.Start)
	w.String(2, m.ConversationID)
	w.Uint32(3, m.Flags)
	w.String(5, m.WakeWordPhrase)
	return w.Data()
}

type VoiceAssistantResponse struct {
	Port  uint32
	Error bool
}

func DecodeVoiceAssistantResponse(b []byte) (VoiceAssistantResponse, error) {
	fs, err := Fields(b)
	if err != nil {
		return VoiceAssistantResponse{}, err
	}
	return VoiceAssistantResponse{Port: getUint32(fs, 1), Error: getBool(fs, 2)}, nil
}

type VoiceAssistantEventData struct {
	Name  string
	Value string
}

type VoiceAssistantEventResponse struct {
	EventType uint32
	Data      []VoiceAssistantEventData
}

func DecodeVoiceAssistantEvent(b []byte) (VoiceAssistantEventResponse, error) {
	fs, err := Fields(b)
	if err != nil {
		return VoiceAssistantEventResponse{}, err
	}
	out := VoiceAssistantEventResponse{EventType: getUint32(fs, 1)}
	for _, f := range fs {
		if f.Num == 2 && f.Wire == wireBytes {
			sub, err := Fields(f.Bytes)
			if err != nil {
				return out, err
			}
			out.Data = append(out.Data, VoiceAssistantEventData{Name: getString(sub, 1), Value: getString(sub, 2)})
		}
	}
	return out, nil
}

type VoiceAssistantAudio struct {
	Data []byte
	End  bool
}

func EncodeVoiceAssistantAudio(m VoiceAssistantAudio) []byte {
	var w Writer
	w.Bytes(1, m.Data)
	w.Bool(2, m.End)
	return w.Data()
}

func DecodeVoiceAssistantAudio(b []byte) (VoiceAssistantAudio, error) {
	fs, err := Fields(b)
	if err != nil {
		return VoiceAssistantAudio{}, err
	}
	return VoiceAssistantAudio{Data: append([]byte(nil), getBytes(fs, 1)...), End: getBool(fs, 2)}, nil
}

type VoiceAssistantAnnounceRequest struct {
	MediaID           string
	Text              string
	PreannounceMedia  string
	StartConversation bool
}

func DecodeVoiceAssistantAnnounce(b []byte) (VoiceAssistantAnnounceRequest, error) {
	fs, err := Fields(b)
	if err != nil {
		return VoiceAssistantAnnounceRequest{}, err
	}
	return VoiceAssistantAnnounceRequest{MediaID: getString(fs, 1), Text: getString(fs, 2), PreannounceMedia: getString(fs, 3), StartConversation: getBool(fs, 4)}, nil
}

func EncodeAnnounceFinished(success bool) []byte {
	var w Writer
	w.Bool(1, success)
	return w.Data()
}

// VoiceAssistantEvent encodes a client->server event response.
func EncodeVoiceAssistantEvent(m VoiceAssistantEventResponse) []byte {
	var w Writer
	w.Uint32(1, m.EventType)
	for _, d := range m.Data {
		var sub Writer
		sub.String(1, d.Name)
		sub.String(2, d.Value)
		w.Message(2, sub.Data())
	}
	return w.Data()
}
