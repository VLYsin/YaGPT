package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type stationUpdateManifest struct {
	Version   string `json:"version"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	Signature string `json:"signature"`
}

func updateSigningPayload(m stationUpdateManifest) []byte {
	return []byte("yagpt-station-update-v1\n" + m.Version + "\n" + fmt.Sprint(m.Size) + "\n" + strings.ToLower(m.SHA256))
}

func readUpdatePubKey(path string) (ed25519.PublicKey, error) {
	raw, e := os.ReadFile(path)
	if e != nil || len(raw) > 128 {
		return nil, errors.New("update public key unavailable")
	}
	b, e := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if e != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("invalid update public key")
	}
	return ed25519.PublicKey(b), nil
}

func verifyUpdateFile(path, manifestPath, pubkeyPath string) (stationUpdateManifest, error) {
	var m stationUpdateManifest
	raw, e := os.ReadFile(manifestPath)
	if e != nil || len(raw) > 16384 {
		return m, errors.New("update manifest unavailable")
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if d.Decode(&m) != nil || d.Decode(new(any)) != io.EOF {
		return m, errors.New("invalid update manifest")
	}
	if m.Version == "" || len(m.Version) > 32 || m.Size < 1 || m.Size > 64<<20 || len(m.SHA256) != 64 {
		return m, errors.New("invalid update fields")
	}
	if strings.Trim(m.Version, "0123456789.-abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		return m, errors.New("invalid update version")
	}
	sig, e := base64.StdEncoding.DecodeString(m.Signature)
	if e != nil || len(sig) != ed25519.SignatureSize {
		return m, errors.New("invalid update signature")
	}
	pub, e := readUpdatePubKey(pubkeyPath)
	if e != nil || !ed25519.Verify(pub, updateSigningPayload(m), sig) {
		return m, errors.New("update signature rejected")
	}
	f, e := os.Open(path)
	if e != nil {
		return m, errors.New("update file unavailable")
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() != m.Size {
		return m, errors.New("update file size mismatch")
	}
	h := sha256.New()
	if _, e = io.Copy(h, io.LimitReader(f, m.Size+1)); e != nil {
		return m, errors.New("update read failed")
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), m.SHA256) {
		return m, errors.New("update hash mismatch")
	}
	return m, nil
}

func installVerifiedUpdate(file, target string, m stationUpdateManifest) error {
	if !filepath.IsAbs(target) {
		return errors.New("target must be absolute")
	}
	if st, e := os.Lstat(target); e != nil || !st.Mode().IsRegular() {
		return errors.New("target binary unavailable")
	}
	backup := target + ".rollback"
	if _, e := os.Lstat(backup); e == nil {
		return errors.New("rollback copy already exists")
	}
	dir := filepath.Dir(target)
	tmp, e := os.OpenFile(filepath.Join(dir, ".update-"+filepath.Base(target)+"-tmp"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if e != nil {
		return errors.New("cannot stage update")
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	src, e := os.Open(file)
	if e != nil {
		tmp.Close()
		return e
	}
	_, e = io.Copy(tmp, io.LimitReader(src, m.Size+1))
	src.Close()
	if e == nil {
		e = tmp.Sync()
	}
	ce := tmp.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if e = os.Rename(target, backup); e != nil {
		return e
	}
	if e = os.Rename(tmpName, target); e != nil {
		_ = os.Rename(backup, target)
		return e
	}
	if e = os.Chmod(target, 0755); e != nil {
		_ = os.Remove(target)
		_ = os.Rename(backup, target)
		return e
	}
	if d, er := os.Open(dir); er == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

func rollbackUpdate(target string) error {
	backup := target + ".rollback"
	if st, e := os.Lstat(backup); e != nil || !st.Mode().IsRegular() {
		return errors.New("rollback binary unavailable")
	}
	if st, e := os.Lstat(target); e != nil || !st.Mode().IsRegular() {
		return errors.New("target binary unavailable")
	}
	tmp := target + ".rollback-tmp"
	_ = os.Remove(tmp)
	if e := os.Rename(target, tmp); e != nil {
		return e
	}
	if e := os.Rename(backup, target); e != nil {
		_ = os.Rename(tmp, target)
		return e
	}
	_ = os.Remove(tmp)
	if d, e := os.Open(filepath.Dir(target)); e == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

func runUpdateCommand(cmd string, args []string) error {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	target := fs.String("target", "/data/opt/bin/yagpt-station", "installed binary")
	if cmd == "update-verify" || cmd == "update-apply" {
		file := fs.String("file", "", "downloaded binary")
		manifest := fs.String("manifest", "", "signed manifest JSON")
		pub := fs.String("pubkey", "", "base64 Ed25519 public key")
		if e := fs.Parse(args); e != nil {
			return e
		}
		if *file == "" || *manifest == "" || *pub == "" {
			return errors.New("update requires --file, --manifest and --pubkey")
		}
		m, e := verifyUpdateFile(*file, *manifest, *pub)
		if e != nil {
			return e
		}
		if cmd == "update-verify" {
			fmt.Printf("verified %s %s\n", m.Version, m.SHA256)
			return nil
		}
		return installVerifiedUpdate(*file, *target, m)
	}
	if e := fs.Parse(args); e != nil {
		return e
	}
	return rollbackUpdate(*target)
}
