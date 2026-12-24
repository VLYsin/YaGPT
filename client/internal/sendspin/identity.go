// Package sendspin contains pure-Go building blocks for the Sendspin
// protocol (Music Assistant multi-room audio): identities, PSK helpers,
// JSON message types, binary framing and audio chunk parsing.
//
// Phase 1 implements the wire primitives; Noise transport, connection
// management and audio playback are wired in later phases (see
// client/docs/pulsar.md).
package sendspin

import (
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// ProtocolVersion is the core message version understood by this package.
const ProtocolVersion = 1

// Noise cipher suite identifiers from the Sendspin specification.
const (
	SuiteChaChaPoly = "25519_ChaChaPoly_SHA256"
	SuiteAESGCM     = "25519_AESGCM_SHA256"
)

// PSK categories defined by the specification.
const (
	PSKCategoryLongTerm = "lt"
	PSKCategoryPairing  = "pr"
	PSKCategorySentinel = "sn"
)

// SentinelPSKBase64 is the public Sentinel pre-shared key from the spec
// (NotS / sentinel fallback for unpaired connections).
const SentinelPSKBase64 = "GFsV9tLaSQm9HcFWpKsgYQOr7wFTvNtUkmFwuVz3zoo"

// SentinelPSK returns the Sentinel PSK bytes.
func SentinelPSK() []byte {
	b, err := base64.RawURLEncoding.DecodeString(SentinelPSKBase64)
	if err != nil || len(b) != 32 {
		panic("sendspin: invalid sentinel psk")
	}
	return b
}

// PSKID returns the base64url(SHA-256(psk)) identifier sent in noise message 1.
func PSKID(psk []byte) string {
	sum := sha256.Sum256(psk)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Identity is the persistent client identity (Curve25519 static key pair).
type Identity struct {
	PrivateKey []byte // 32 bytes
	PublicKey  []byte // 32 bytes
}

// GenerateIdentity creates a new random identity.
func GenerateIdentity() (*Identity, error) {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return &Identity{PrivateKey: key.Bytes(), PublicKey: key.PublicKey().Bytes()}, nil
}

// ClientID returns the base64url public key (43 characters, no padding).
func (i Identity) ClientID() string {
	return base64.RawURLEncoding.EncodeToString(i.PublicKey)
}

type identityFile struct {
	ClientID   string `json:"client_id"`
	PrivateKey string `json:"private_key"`
}

// SaveIdentity writes the identity to a private JSON file (0600).
func SaveIdentity(path string, id Identity) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(identityFile{
		ClientID:   id.ClientID(),
		PrivateKey: base64.RawURLEncoding.EncodeToString(id.PrivateKey),
	}, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// LoadIdentity reads a saved identity and validates its public key.
func LoadIdentity(path string) (Identity, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Identity{}, err
	}
	var f identityFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return Identity{}, err
	}
	priv, err := base64.RawURLEncoding.DecodeString(f.PrivateKey)
	if err != nil || len(priv) != 32 {
		return Identity{}, errors.New("sendspin: invalid private key")
	}
	key, err := ecdh.X25519().NewPrivateKey(priv)
	if err != nil {
		return Identity{}, err
	}
	id := Identity{PrivateKey: priv, PublicKey: key.PublicKey().Bytes()}
	if f.ClientID != "" && f.ClientID != id.ClientID() {
		return Identity{}, errors.New("sendspin: client_id does not match key")
	}
	return id, nil
}

// LoadOrCreateIdentity loads an identity or creates and saves a new one.
func LoadOrCreateIdentity(path string) (Identity, error) {
	id, err := LoadIdentity(path)
	if err == nil {
		return id, nil
	}
	if !os.IsNotExist(err) {
		return Identity{}, err
	}
	fresh, err := GenerateIdentity()
	if err != nil {
		return Identity{}, err
	}
	if err := SaveIdentity(path, *fresh); err != nil {
		return Identity{}, err
	}
	return *fresh, nil
}
