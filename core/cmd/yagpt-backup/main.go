// Linux-only, offline metadata archive. No network, archive extraction, or live writes.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

var limits = map[string]int64{"alarms.json": 1 << 20, "notes.json": 512 << 10, "reminders.json": 512 << 10, "playlists.json": 256 << 10, "voice-settings.json": 4096}

const indexName = "media-index.json"
const archiveLimit = 5 << 20

var invalid = errors.New("invalid or unsafe file")

type entry struct {
	Name string `json:"name"`
	Size int    `json:"size"`
	Hash string `json:"sha256"`
	Data []byte `json:"data"`
}
type archive struct {
	Version int     `json:"format_version"`
	Entries []entry `json:"entries"`
}
type asset struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	WAVBytes int64  `json:"wav_bytes"`
}

func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func dir(p string) (*os.File, error) {
	a, e := filepath.Abs(p)
	if e != nil {
		return nil, e
	}
	const flags = syscall.O_RDONLY | syscall.O_CLOEXEC | syscall.O_DIRECTORY | syscall.O_NOFOLLOW
	fd, e := syscall.Open("/", flags, 0)
	if e != nil {
		return nil, e
	}
	for _, n := range strings.Split(a, "/") {
		if n == "" {
			continue
		}
		next, err := syscall.Openat(fd, n, flags, 0)
		syscall.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), "dir"), nil
}
func file(d *os.File, n string) (*os.File, error) {
	if filepath.Base(n) != n || n == "." || n == ".." {
		return nil, invalid
	}
	fd, e := syscall.Openat(int(d.Fd()), n, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, e
	}
	var st syscall.Stat_t
	if e = syscall.Fstat(fd, &st); e != nil || st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0 {
		syscall.Close(fd)
		return nil, invalid
	}
	return os.NewFile(uintptr(fd), n), nil
}
func read(d *os.File, n string, limit int64) ([]byte, error) {
	f, e := file(d, n)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, invalid
	}
	return b, e
}
func index(d *os.File) ([]byte, error) {
	fd, e := syscall.Openat(int(d.Fd()), "media", syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if e != nil {
		return nil, e
	}
	md := os.NewFile(uintptr(fd), "media")
	defer md.Close()
	names, e := md.Readdirnames(130)
	if e != nil && e != io.EOF {
		return nil, e
	}
	if len(names) >= 130 {
		return nil, invalid
	}
	sort.Strings(names)
	items := []asset{}
	for _, n := range names {
		if len(n) != 32 || strings.Trim(n, "0123456789abcdef") != "" {
			continue
		}
		f, e := file(md, n)
		if e != nil {
			return nil, e
		}
		var prefix [128]byte
		_, e = io.ReadFull(f, prefix[:])
		st, stErr := f.Stat()
		f.Close()
		if e != nil || stErr != nil || st.Size() < 172 || st.Size() > 24<<20+128 || prefix[0] == 0 || prefix[0] > 127 {
			return nil, invalid
		}
		title := string(prefix[1 : 1+int(prefix[0])])
		if !utf8.ValidString(title) || strings.IndexFunc(title, unicode.IsControl) >= 0 {
			return nil, invalid
		}
		items = append(items, asset{n, title, st.Size() - 128})
		if len(items) > 64 {
			return nil, invalid
		}
	}
	return json.Marshal(items)
}
func snapshot(d *os.File) (archive, error) {
	var a = archive{1, []entry{}}
	names := []string{indexName}
	for n := range limits {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		var b []byte
		var e error
		if n == indexName {
			b, e = index(d)
		} else {
			b, e = read(d, n, limits[n])
		}
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil || !json.Valid(b) {
			return archive{}, fmt.Errorf("%s: invalid or unsafe source", n)
		}
		a.Entries = append(a.Entries, entry{n, len(b), digest(b), b})
	}
	return a, nil
}
func verify(b []byte) (archive, error) {
	var a archive
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.DisallowUnknownFields()
	if len(b) > archiveLimit || decoder.Decode(&a) != nil || decoder.Decode(new(any)) != io.EOF || a.Version != 1 || a.Entries == nil || len(a.Entries) > len(limits)+1 {
		return archive{}, invalid
	}
	seen := map[string]bool{}
	for _, x := range a.Entries {
		limit, ok := limits[x.Name]
		if x.Name == indexName {
			limit, ok = 64<<10, true
		}
		if !ok || seen[x.Name] || x.Size != len(x.Data) || int64(x.Size) > limit || x.Hash != digest(x.Data) || !json.Valid(x.Data) {
			return archive{}, invalid
		}
		seen[x.Name] = true
	}
	return a, nil
}
func save(a archive, p string) error {
	d, e := dir(filepath.Dir(p))
	if e != nil {
		return e
	}
	defer d.Close()
	st, e := d.Stat()
	if e != nil || st.Mode().Perm()&0077 != 0 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return errors.New("output directory must be owned and private (0700)")
	}
	n := filepath.Base(p)
	if !strings.HasSuffix(n, ".yabackup") {
		return errors.New("output must end in .yabackup")
	}
	if n == "." || n == ".." || n == "/" {
		return invalid
	}
	// Keep the opened directory pinned through staging/linking; link never replaces an existing name.
	path := fmt.Sprintf("/proc/self/fd/%d", d.Fd())
	f, e := os.CreateTemp(path, ".yagpt-archive-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if e = json.NewEncoder(f).Encode(a); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Link(f.Name(), filepath.Join(path, n)); e != nil {
		return e
	}
	if e = os.Remove(f.Name()); e != nil {
		return e
	}
	return d.Sync()
}
func load(p string) (archive, error) {
	d, e := dir(filepath.Dir(p))
	if e != nil {
		return archive{}, e
	}
	defer d.Close()
	b, e := read(d, filepath.Base(p), archiveLimit)
	if e != nil {
		return archive{}, e
	}
	return verify(b)
}
func run(args []string, w io.Writer) error {
	if len(args) == 3 && args[0] == "create" {
		d, e := dir(args[1])
		if e != nil {
			return e
		}
		defer d.Close()
		a, e := snapshot(d)
		if e != nil {
			return e
		}
		if e = save(a, args[2]); e != nil {
			return e
		}
		fmt.Fprintf(w, "Created private archive: %d metadata files. No audio or credentials.\n", len(a.Entries))
		return nil
	}
	if len(args) == 2 && args[0] == "inspect" {
		a, e := load(args[1])
		if e != nil {
			return e
		}
		for _, x := range a.Entries {
			fmt.Fprintf(w, "%s %d bytes verified\n", x.Name, x.Size)
		}
		return nil
	}
	if len(args) == 3 && args[0] == "restore-dry-run" {
		a, e := load(args[1])
		if e != nil {
			return e
		}
		d, e := dir(args[2])
		if e != nil {
			return e
		}
		defer d.Close()
		for _, x := range a.Entries {
			if x.Name == indexName {
				fmt.Fprintln(w, "media-index.json: inventory only (audio excluded)")
				continue
			}
			b, e := read(d, x.Name, limits[x.Name])
			result := "identical"
			if errors.Is(e, os.ErrNotExist) {
				result = "missing"
			} else if e != nil {
				return fmt.Errorf("%s: unsafe destination", x.Name)
			} else if digest(b) != x.Hash {
				result = "differs"
			}
			fmt.Fprintf(w, "%s: %s\n", x.Name, result)
		}
		fmt.Fprintln(w, "Dry run: no files changed.")
		return nil
	}
	return errors.New("usage: create STATE_DIR NEW_ARCHIVE | inspect ARCHIVE | restore-dry-run ARCHIVE TARGET_DIR")
}
func main() {
	if e := run(os.Args[1:], os.Stdout); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
