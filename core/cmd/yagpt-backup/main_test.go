package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func private(t *testing.T) string {
	p := t.TempDir()
	if e := os.Chmod(p, 0700); e != nil {
		t.Fatal(e)
	}
	return p
}
func TestPrivateRoundtripAndDryRun(t *testing.T) {
	src, out, target := private(t), private(t), private(t)
	for n, v := range map[string]string{"notes.json": "[{\"text\":\"private example\"}]", "api-token": "synthetic-not-an-actual-credential", "device.json": "sensitive-placeholder"} {
		if e := os.WriteFile(filepath.Join(src, n), []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	path := filepath.Join(out, "test.yabackup")
	var log bytes.Buffer
	if e := run([]string{"create", src, path}, &log); e != nil {
		t.Fatal(e)
	}
	a, e := load(path)
	if e != nil || len(a.Entries) != 1 || a.Entries[0].Name != "notes.json" {
		t.Fatal("incorrect inventory", e)
	}
	if e = run([]string{"inspect", path}, &log); e != nil {
		t.Fatal(e)
	}
	if e = run([]string{"restore-dry-run", path, target}, &log); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(log.String(), "notes.json: missing") || strings.Contains(log.String(), "private example") {
		t.Fatal("bad diagnostic")
	}
	if _, e = os.Stat(filepath.Join(target, "notes.json")); !os.IsNotExist(e) {
		t.Fatal("dry run wrote")
	}
	if e = run([]string{"create", src, path}, &log); e == nil {
		t.Fatal("replaced existing backup")
	}
	st, e := os.Stat(path)
	if e != nil || st.Mode().Perm() != 0600 {
		t.Fatal("unsafe mode")
	}
	a.Entries[0].Data = []byte("[]")
	b, _ := json.Marshal(a)
	if _, e = verify(b); e == nil {
		t.Fatal("tamper accepted")
	}
}
func TestUnsafeSourcesAndDestinations(t *testing.T) {
	src, out := private(t), private(t)
	n := filepath.Join(src, "alarms.json")
	if e := os.Symlink("/dev/null", n); e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(out, "a.yabackup")
	if e := run([]string{"create", src, p}, &bytes.Buffer{}); e == nil {
		t.Fatal("followed symlink")
	}
	if _, e := os.Stat(p); !os.IsNotExist(e) {
		t.Fatal("partial output")
	}
	os.Remove(n)
	os.WriteFile(n, []byte("[]"), 0644)
	if e := run([]string{"create", src, p}, &bytes.Buffer{}); e == nil {
		t.Fatal("world-readable input accepted")
	}
	os.Chmod(n, 0600)
	os.Link(n, n+".link")
	if e := run([]string{"create", src, p}, &bytes.Buffer{}); e == nil {
		t.Fatal("hardlink accepted")
	}
	os.Remove(n + ".link")
	os.Chmod(out, 0755)
	if e := run([]string{"create", src, p}, &bytes.Buffer{}); e == nil {
		t.Fatal("shared output directory accepted")
	}
}
func TestMediaMetadataOnly(t *testing.T) {
	src := private(t)
	md := filepath.Join(src, "media")
	os.Mkdir(md, 0700)
	obj := make([]byte, 128+200)
	obj[0] = 4
	copy(obj[1:], "Demo")
	copy(obj[128:], "synthetic-wav-bytes-excluded")
	os.WriteFile(filepath.Join(md, strings.Repeat("a", 32)), obj, 0600)
	d, e := dir(src)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	a, e := snapshot(d)
	if e != nil || len(a.Entries) != 1 {
		t.Fatal(e)
	}
	if !bytes.Contains(a.Entries[0].Data, []byte("Demo")) || bytes.Contains(a.Entries[0].Data, []byte("wav-bytes")) {
		t.Fatal("inventory failure")
	}
}
