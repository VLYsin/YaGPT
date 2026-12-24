package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestUpdateVerifyInstallRollback(t *testing.T) {
	dir := t.TempDir()
	pub, priv, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	pubPath := filepath.Join(dir, "pubkey")
	if e = os.WriteFile(pubPath, []byte(base64.StdEncoding.EncodeToString(pub)+"\n"), 0600); e != nil {
		t.Fatal(e)
	}
	bin := filepath.Join(dir, "yagpt-station")
	if e = os.WriteFile(bin, []byte("old"), 0755); e != nil {
		t.Fatal(e)
	}
	newPath := filepath.Join(dir, "new")
	if e = os.WriteFile(newPath, []byte("new-binary"), 0644); e != nil {
		t.Fatal(e)
	}
	sum := sha256.Sum256([]byte("new-binary"))
	m := stationUpdateManifest{Version: "1.2.3", Size: 10, SHA256: hex.EncodeToString(sum[:])}
	m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, updateSigningPayload(m)))
	mb, _ := json.Marshal(m)
	mp := filepath.Join(dir, "manifest.json")
	if e = os.WriteFile(mp, mb, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = verifyUpdateFile(newPath, mp, pubPath); e != nil {
		t.Fatal(e)
	}
	if e = installVerifiedUpdate(newPath, bin, m); e != nil {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(bin)
	if string(got) != "new-binary" {
		t.Fatal(string(got))
	}
	if st, _ := os.Stat(bin); st.Mode().Perm() != 0755 {
		t.Fatal(st.Mode())
	}
	if e = rollbackUpdate(bin); e != nil {
		t.Fatal(e)
	}
	got, _ = os.ReadFile(bin)
	if string(got) != "old" {
		t.Fatal(string(got))
	}
	// Tampered manifest/hash is rejected.
	m.SHA256 = "0000000000000000000000000000000000000000000000000000000000000000"
	mb, _ = json.Marshal(m)
	_ = os.WriteFile(mp, mb, 0600)
	if _, e = verifyUpdateFile(newPath, mp, pubPath); e == nil {
		t.Fatal("tampered manifest accepted")
	}
}
