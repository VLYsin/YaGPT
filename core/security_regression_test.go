package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeviceReservedOwner(t *testing.T) {
	s := testCore(t)
	path := filepath.Join(t.TempDir(), "device.json")
	b, _ := json.Marshal(deviceConfig{ID: "admin", Token: strings.Repeat("b", 64), Provider: "mock", Timezone: "UTC"})
	if e := os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := loadDevice(path, s); e == nil {
		t.Fatal("device could use admin owner")
	}
}
func TestStagedOAuthClientID(t *testing.T) {
	if _, e := resolveIssuedClientID("dynamic_agent_client", "bad"); e == nil {
		t.Fatal("invalid dynamic id")
	}
	v, e := resolveIssuedClientID("dynamic_agent_client", "oaiapp_valid")
	if e != nil || v != "oaiapp_valid" {
		t.Fatal(v, e)
	}
	if _, e = resolveIssuedClientID("oaiapp_existing", "oaiapp_other"); e == nil {
		t.Fatal("changed identity")
	}
	v, e = resolveIssuedClientID("oaiapp_existing", "")
	if e != nil || v != "oaiapp_existing" {
		t.Fatal(v, e)
	}
}
