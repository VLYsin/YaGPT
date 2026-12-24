package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOfflineBundle(t *testing.T) {
	base := t.TempDir()
	if e := os.Chmod(base, 0700); e != nil {
		t.Fatal(e)
	}
	now := time.Unix(1700000000, 0)
	k := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32))
	c := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "fixture.invalid"}, DNSNames: []string{"fixture.invalid"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, e := x509.CreateCertificate(nil, c, c, k.Public(), k)
	if e != nil {
		t.Fatal(e)
	}
	cert := filepath.Join(base, "trusted.crt")
	if e = os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); e != nil {
		t.Fatal(e)
	}
	dir := filepath.Join(base, "bundle")
	args := []string{"prepare", "--bundle", dir, "--id", "fixture", "--cert", cert, "--server", "https://fixture.invalid:8443"}
	r := func() *bytes.Reader { return bytes.NewReader(bytes.Repeat([]byte{5}, 32)) }
	var out bytes.Buffer
	if e = run(args, &out, r(), now); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(out.String(), strings.Repeat("05", 32)) {
		t.Fatal("secret printed")
	}
	if e = run(args, &out, r(), now); e == nil {
		t.Fatal("overwritten")
	}
	checkargs := []string{"check", "--bundle", dir}
	if e = run(checkargs, &out, r(), now); e != nil {
		t.Fatal(e)
	}
	if e = run(checkargs, &out, r(), now.Add(time.Hour)); e == nil {
		t.Fatal("expired cert accepted")
	}
	if e = os.Chmod(filepath.Join(dir, "config.json"), 0644); e != nil {
		t.Fatal(e)
	}
	if e = run(checkargs, &out, r(), now); e == nil {
		t.Fatal("public config accepted")
	}
	os.Chmod(filepath.Join(dir, "config.json"), 0600)
	alias := filepath.Join(base, "alias")
	os.Symlink(dir, alias)
	if e = run([]string{"check", "--bundle", alias}, &out, r(), now); e == nil {
		t.Fatal("symlink accepted")
	}
	if e = run([]string{"prepare", "--bundle", filepath.Join(base, "wrong"), "--id", "fixture", "--cert", cert, "--server", "https://wrong.invalid"}, &out, r(), now); e == nil {
		t.Fatal("SAN mismatch")
	}
	if e = run([]string{"token"}, &out, r(), now); e == nil {
		t.Fatal("implicit token output")
	}
	out.Reset()
	if e = run([]string{"token", "--stdout"}, &out, r(), now); e != nil || out.String() != strings.Repeat("05", 32)+"\n" {
		t.Fatal("explicit token flag")
	}
	os.WriteFile(filepath.Join(dir, "registration.json"), []byte("{}"), 0600)
	if e = run(checkargs, &out, r(), now); e == nil {
		t.Fatal("digest mismatch accepted")
	}
}
