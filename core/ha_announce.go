package main

import (
	"path/filepath"
	"strings"
)

// Optional inbound Home Assistant announcements. Never use the outbound HA
// access token or fall back to admin authorization. Re-read the private file
// for each request so revocation and rotation do not require a restart.
func (s *core) haAnnouncementToken() string {
	b, err := readLocalState(filepath.Join(dataDir, "secrets", "ha-announce-token"), 66, 0600)
	if err != nil {
		return ""
	}
	token := strings.TrimSpace(string(b))
	if !fixedLowerHex(token) || token == s.token || s.device != nil && token == s.device.snapshot().Token {
		return ""
	}
	if d := s.registry; d != nil {
		digest := tokenDigest(token)
		d.mu.RLock()
		defer d.mu.RUnlock()
		for _, record := range d.records {
			if record.Digest == digest {
				return ""
			}
		}
	}
	return token
}
