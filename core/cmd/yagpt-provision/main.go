// Offline bundle preparation and verification. Never connects, installs or runs a client.
package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const version = "1.0"

var idRE = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")

type config struct {
	Server      string `json:"server"`
	ID          string `json:"id"`
	Token       string `json:"token"`
	Certificate string `json:"certificate"`
	StateDir    string `json:"state_dir"`
}
type registration struct {
	ID     string `json:"id"`
	Digest string `json:"sha256"`
}

func digest(s string) string { b := sha256.Sum256([]byte(s)); return hex.EncodeToString(b[:]) }
func validID(s string) bool  { return idRE.MatchString(s) && !strings.EqualFold(s, "admin") }
func validToken(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && strings.ToLower(s) == s
}
func gen(r io.Reader) (string, error) {
	var b [32]byte
	if _, e := io.ReadFull(r, b[:]); e != nil {
		return "", errors.New("random source unavailable")
	}
	return hex.EncodeToString(b[:]), nil
}
func clean(s string) bool        { return filepath.IsAbs(s) && filepath.Clean(s) == s && s != "/" }
func noSymlink(path string) bool { s, e := filepath.EvalSymlinks(path); return e == nil && s == path }
func owner(s os.FileInfo) bool {
	v, ok := s.Sys().(*syscall.Stat_t)
	return ok && v.Uid == uint32(os.Geteuid())
}
func parentOK(path string) bool {
	if !clean(path) || !noSymlink(path) {
		return false
	}
	s, e := os.Stat(path)
	return e == nil && s.IsDir() && owner(s) && s.Mode().Perm()&0022 == 0
}
func read(path string, n int64, private bool) ([]byte, error) {
	if !clean(path) || !noSymlink(path) {
		return nil, errors.New("absolute non-symlink path required")
	}
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	s, e := f.Stat()
	if e != nil || !s.Mode().IsRegular() || s.Mode().Perm()&0022 != 0 || private && (!owner(s) || s.Mode().Perm() != 0600) || s.Size() > n {
		return nil, errors.New("invalid file permissions, type or size")
	}
	b, e := io.ReadAll(io.LimitReader(f, n+1))
	if int64(len(b)) > n {
		return nil, errors.New("oversize")
	}
	return b, e
}
func origin(s string) (string, error) {
	u, e := url.Parse(s)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" {
		return "", errors.New("expected dedicated HTTPS origin")
	}
	return u.Hostname(), nil
}
func certOK(b []byte, host string, now time.Time) error {
	p, rest := pem.Decode(b)
	if p == nil || p.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return errors.New("expected one public PEM server certificate")
	}
	c, e := x509.ParseCertificate(p.Bytes)
	if e != nil || now.Before(c.NotBefore) || !now.Before(c.NotAfter) || c.VerifyHostname(host) != nil {
		return errors.New("invalid, expired or SAN-mismatched certificate")
	}
	pool := x509.NewCertPool()
	pool.AddCert(c)
	_, e = c.Verify(x509.VerifyOptions{Roots: pool, DNSName: host, CurrentTime: now})
	return e
}
func put(path string, b []byte, mode os.FileMode) error {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, mode)
	if e != nil {
		return e
	}
	defer f.Close()
	if _, e = f.Write(b); e != nil {
		return e
	}
	return f.Sync()
}
func encode(v any) []byte { b, _ := json.MarshalIndent(v, "", "  "); return append(b, '\n') }
func prepare(dir, host, id, cert, target string, r io.Reader, now time.Time) error {
	if !clean(dir) || !parentOK(filepath.Dir(dir)) || !clean(target) || !validID(id) {
		return errors.New("invalid bundle path, private parent, target or ID")
	}
	h, e := origin(host)
	if e != nil {
		return e
	}
	crt, e := read(cert, 65536, false)
	if e != nil {
		return e
	}
	if e = certOK(crt, h, now); e != nil {
		return e
	}
	if e = os.Mkdir(dir, 0700); e != nil {
		return fmt.Errorf("new directory required: %w", e)
	}
	success := false
	defer func() {
		if !success {
			for _, n := range []string{"config.json", "server.crt", "registration.json"} {
				_ = os.Remove(filepath.Join(dir, n))
			}
			_ = os.Remove(dir)
		}
	}()
	tok, e := gen(r)
	if e != nil {
		return e
	}
	cfg := config{host, id, tok, filepath.Join(target, "server.crt"), filepath.Join(target, "state")}
	for _, p := range []struct {
		n string
		b []byte
	}{{"server.crt", crt}, {"registration.json", encode(registration{id, digest(tok)})}, {"config.json", encode(cfg)}} {
		if e = put(filepath.Join(dir, p.n), p.b, 0600); e != nil {
			return e
		}
	}
	d, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer d.Close()
	if e = d.Sync(); e != nil {
		return e
	}
	success = true
	return nil
}
func architecture(path, want string) error {
	if !clean(path) || !noSymlink(path) {
		return errors.New("absolute non-symlink ELF required")
	}
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 || st.Size() > 128<<20 {
		return errors.New("unsafe ELF file")
	}
	x, e := elf.NewFile(f)
	if e != nil {
		return e
	}
	if x.Type != elf.ET_EXEC && x.Type != elf.ET_DYN {
		return errors.New("not an executable ELF")
	}
	if x.Data != elf.ELFDATA2LSB {
		return errors.New("expected little-endian ELF")
	}
	if want == "arm64" && x.Machine == elf.EM_AARCH64 && x.Class == elf.ELFCLASS64 || want == "arm" && x.Machine == elf.EM_ARM && x.Class == elf.ELFCLASS32 {
		return nil
	}
	return errors.New("wrong ELF architecture")
}
func strict(b []byte, v any) bool {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}
func check(dir, target, binary, arch string, now time.Time) error {
	if !parentOK(dir) || !clean(target) {
		return errors.New("invalid bundle directory or target")
	}
	s, e := os.Stat(dir)
	if e != nil || s.Mode().Perm() != 0700 {
		return errors.New("bundle directory must be 0700")
	}
	cb, e := read(filepath.Join(dir, "config.json"), 8192, true)
	if e != nil {
		return e
	}
	var c config
	if !strict(cb, &c) || !validID(c.ID) || !validToken(c.Token) || c.Certificate != filepath.Join(target, "server.crt") || c.StateDir != filepath.Join(target, "state") {
		return errors.New("invalid config")
	}
	h, e := origin(c.Server)
	if e != nil {
		return e
	}
	crt, e := read(filepath.Join(dir, "server.crt"), 65536, false)
	if e != nil {
		return e
	}
	if e = certOK(crt, h, now); e != nil {
		return e
	}
	b, e := read(filepath.Join(dir, "registration.json"), 1024, true)
	if e != nil {
		return e
	}
	var reg registration
	if !strict(b, &reg) || reg.ID != c.ID || reg.Digest != digest(c.Token) {
		return errors.New("registration digest mismatch")
	}
	if binary != "" {
		return architecture(binary, arch)
	}
	return nil
}
func run(a []string, out io.Writer, r io.Reader, now time.Time) error {
	if len(a) == 0 {
		return errors.New("use version, prepare, check or token --stdout")
	}
	if a[0] == "version" && len(a) == 1 {
		fmt.Fprintln(out, version)
		return nil
	}
	if a[0] == "token" && len(a) == 2 && a[1] == "--stdout" {
		v, e := gen(r)
		if e == nil {
			_, e = fmt.Fprintln(out, v)
		}
		return e
	}
	fs := flag.NewFlagSet("provision", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dir := fs.String("bundle", "", "new offline directory")
	target := fs.String("target-dir", "/data/opt/etc/yagpt-client", "absolute device directory")
	server := fs.String("server", "", "dedicated https origin")
	id := fs.String("id", "", "device ID")
	cert := fs.String("cert", "", "trusted public certificate")
	bin := fs.String("binary", "", "optional client ELF")
	arch := fs.String("arch", "arm64", "expected client ELF architecture")
	if e := fs.Parse(a[1:]); e != nil || fs.NArg() != 0 {
		return errors.New("invalid arguments")
	}
	switch a[0] {
	case "prepare":
		if *bin != "" {
			if e := architecture(*bin, *arch); e != nil {
				return e
			}
		}
		if e := prepare(*dir, *server, *id, *cert, *target, r, now); e != nil {
			return e
		}
		fmt.Fprintln(out, "Prepared offline; no registration or connection performed.")
	case "check":
		if e := check(*dir, *target, *bin, *arch, now); e != nil {
			return e
		}
		fmt.Fprintln(out, "Offline preflight PASS. No network request made; running service health unverified.")
	default:
		return errors.New("use version, prepare, check or token --stdout")
	}
	return nil
}
func main() {
	if e := run(os.Args[1:], os.Stdout, rand.Reader, time.Now()); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
