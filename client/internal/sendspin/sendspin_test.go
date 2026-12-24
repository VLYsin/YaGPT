package sendspin

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestIdentityRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity.json")
	id, err := LoadOrCreateIdentity(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(id.ClientID()) != 43 {
		t.Fatalf("client id length %d", len(id.ClientID()))
	}
	again, err := LoadIdentity(path)
	if err != nil {
		t.Fatal(err)
	}
	if again.ClientID() != id.ClientID() || !bytes.Equal(again.PrivateKey, id.PrivateKey) {
		t.Fatal("identity changed")
	}
	if st, err := statPerm(path); err != nil || st != 0o600 {
		t.Fatalf("identity permissions %o %v", st, err)
	}
}

func TestSentinelPSK(t *testing.T) {
	psk := SentinelPSK()
	if len(psk) != 32 {
		t.Fatalf("psk length %d", len(psk))
	}
	if len(PSKID(psk)) != 43 {
		t.Fatalf("psk id length %d", len(PSKID(psk)))
	}
}

func TestMessagesRoundTrip(t *testing.T) {
	raw, err := MarshalMessage("client/init", ClientInit{ClientID: "id", Version: 1, Suite: SuiteChaChaPoly})
	if err != nil {
		t.Fatal(err)
	}
	typ, payload, err := UnmarshalEnvelope(raw)
	if err != nil || typ != "client/init" {
		t.Fatalf("%q %v", typ, err)
	}
	var init ClientInit
	if err := json.Unmarshal(payload, &init); err != nil || init.ClientID != "id" || init.Suite != SuiteChaChaPoly {
		t.Fatalf("%+v %v", init, err)
	}
	helloRaw, err := MarshalMessage("client/hello", ClientHello{
		Name:           "YaGPT Station",
		SupportedRoles: []string{"player@v1"},
		PlayerSupport: &PlayerSupport{
			SupportedFormats: []AudioFormat{{Codec: "flac", Channels: 2, SampleRate: 48000, BitDepth: 16}},
			BufferCapacity:   512 * 1024,
		},
		SupportedPairMethods: map[string]any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	typ, payload, err = UnmarshalEnvelope(helloRaw)
	if err != nil || typ != "client/hello" {
		t.Fatalf("%q %v", typ, err)
	}
	var hello ClientHello
	if err := json.Unmarshal(payload, &hello); err != nil || hello.PlayerSupport == nil || hello.PlayerSupport.SupportedFormats[0].Codec != "flac" {
		t.Fatalf("%+v %v", hello, err)
	}
	if _, _, err := UnmarshalEnvelope([]byte(`{"type":"x","payload":[]}`)); err == nil {
		t.Fatal("expected payload object error")
	}
}

func TestBinaryAndAudioChunk(t *testing.T) {
	chunk := MarshalAudioChunk(123456789, 5000, []byte{1, 2, 3, 4})
	typ, body, err := DecodeBinaryMessage(chunk)
	if err != nil || typ != BinaryPlayerAudio {
		t.Fatalf("%d %v", typ, err)
	}
	parsed, err := ParseAudioChunk(body)
	if err != nil || parsed.Timestamp != 123456789 || parsed.SendAhead != 5000 || !bytes.Equal(parsed.Data, []byte{1, 2, 3, 4}) {
		t.Fatalf("%+v %v", parsed, err)
	}
	if _, err := ParseAudioChunk([]byte{1, 2, 3}); err == nil {
		t.Fatal("expected short chunk error")
	}
	if _, _, err := DecodeBinaryMessage(nil); err == nil {
		t.Fatal("expected empty message error")
	}
}

func TestReassembler(t *testing.T) {
	r := NewReassembler()
	// First fragment: type=1, flags=first, orig type=4, payload part 1.
	first := EncodeBinaryMessage(BinaryFragment, []byte{fragmentFirst, BinaryPlayerAudio, 'a', 'b'})
	typ, body, complete, err := r.Push(first)
	if err != nil || complete || typ != 0 || body != nil {
		t.Fatalf("first: %d %v %v %v", typ, body, complete, err)
	}
	last := EncodeBinaryMessage(BinaryFragment, []byte{fragmentLast, 'c'})
	typ, body, complete, err = r.Push(last)
	if err != nil || !complete || typ != BinaryPlayerAudio || string(body) != "abc" {
		t.Fatalf("last: %d %q %v %v", typ, body, complete, err)
	}
	// Malformed sequences.
	if _, _, _, err := r.Push(last); err == nil {
		t.Fatal("expected non-first without active error")
	}
	if _, _, _, err := r.Push(first); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := r.Push(EncodeBinaryMessage(BinaryPlayerAudio, make([]byte, 12))); err == nil {
		t.Fatal("expected non-fragment while active error")
	}
}

func statPerm(path string) (os.FileMode, error) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return st.Mode().Perm(), nil
}
