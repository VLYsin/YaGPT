package main

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"unicode"
	"unicode/utf8"
)

// Each immutable object stores a one-byte title length + title in a fixed prefix,
// followed by the unmodified WAV. One rename commits both content and metadata.
const mediaPrefix = 128

type mediaItem struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Bytes      int64  `json:"bytes"`
	DurationMS int64  `json:"duration_ms"`
	SampleRate int    `json:"sample_rate"`
	Channels   int    `json:"channels"`
}
type mediaLibrary struct {
	dir             string
	maxBytes, quota int64
	maxItems        int
	writer          sync.Mutex
}

func newMediaLibrary(dir string) *mediaLibrary {
	return &mediaLibrary{dir: dir, maxBytes: 24 << 20, quota: 256 << 20, maxItems: 64}
}
func mediaIDOK(id string) bool { return len(id) == 32 && strings.Trim(id, "0123456789abcdef") == "" }
func mediaTitleOK(s string) bool {
	return len(s) > 0 && len(s) < mediaPrefix && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}
func mediaDir(path string, create bool) (*os.File, error) {
	if create {
		if e := os.Mkdir(path, 0700); e != nil && !errors.Is(e, os.ErrExist) {
			return nil, e
		}
	}
	fd, e := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if e != nil {
		return nil, e
	}
	return os.NewFile(uintptr(fd), "media"), nil
}
func mediaOpen(d *os.File, n string, flags int) (*os.File, error) {
	fd, e := syscall.Openat(int(d.Fd()), n, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0600)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), n)
	var st syscall.Stat_t
	if e = syscall.Fstat(fd, &st); e != nil || st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Nlink != 1 {
		f.Close()
		return nil, os.ErrInvalid
	}
	return f, nil
}

// Accept PCM16 mono or stereo only; skip bounded optional RIFF chunks without
// materializing payloads. Validate declared byte rate, alignment and duration.
func mediaWAV(r io.ReaderAt, n int64) (item mediaItem, err error) {
	bad := errors.New("invalid PCM WAV")
	var h [16]byte
	if n < 44 {
		return item, bad
	}
	if _, e := r.ReadAt(h[:12], 0); e != nil || string(h[:4]) != "RIFF" || string(h[8:12]) != "WAVE" || int64(binary.LittleEndian.Uint32(h[4:8]))+8 != n {
		return item, bad
	}
	le := binary.LittleEndian
	var data int64
	format := false
	chunks := 0
	for off := int64(12); off < n; {
		chunks++
		if chunks > 64 || n-off < 8 {
			return item, bad
		}
		if _, e := r.ReadAt(h[:8], off); e != nil {
			return item, bad
		}
		kind := string(h[:4])
		sz := int64(le.Uint32(h[4:8]))
		off += 8
		if sz+sz%2 > n-off {
			return item, bad
		}
		switch kind {
		case "fmt ":
			if format || sz != 16 {
				return item, bad
			}
			if _, e := r.ReadAt(h[:], off); e != nil {
				return item, bad
			}
			ch := int(le.Uint16(h[2:4]))
			rate := int(le.Uint32(h[4:8]))
			if le.Uint16(h[:2]) != 1 || (ch != 1 && ch != 2) || rate < 8000 || rate > 48000 || int(le.Uint32(h[8:12])) != rate*2*ch || int(le.Uint16(h[12:14])) != 2*ch || le.Uint16(h[14:]) != 16 {
				return item, bad
			}
			item.Channels = ch
			item.SampleRate = rate
			format = true
		case "data":
			if !format || data != 0 || sz == 0 || sz%int64(2*item.Channels) != 0 {
				return item, bad
			}
			data = sz
		}
		off += sz + sz%2
	}
	if !format || data == 0 {
		return item, bad
	}
	bps := int64(item.SampleRate * 2 * item.Channels)
	if data > 300*bps {
		return item, bad
	}
	item.DurationMS = data * 1000 / bps
	item.Bytes = n
	return item, nil
}
func mediaInspect(f *os.File, id string, limit int64) (mediaItem, *io.SectionReader, error) {
	var p [mediaPrefix]byte
	var item mediaItem
	st, e := f.Stat()
	if e != nil || st.Size() < mediaPrefix+44 || st.Size() > limit+mediaPrefix {
		return item, nil, os.ErrInvalid
	}
	if _, e = f.ReadAt(p[:], 0); e != nil || int(p[0]) >= mediaPrefix {
		return item, nil, os.ErrInvalid
	}
	title := string(p[1 : 1+int(p[0])])
	if !mediaTitleOK(title) {
		return item, nil, os.ErrInvalid
	}
	r := io.NewSectionReader(f, mediaPrefix, st.Size()-mediaPrefix)
	item, e = mediaWAV(r, r.Size())
	item.ID = id
	item.Title = title
	return item, r, e
}
func mediaUnavailable(w http.ResponseWriter) {
	fail(w, 503, "media_storage", "Media storage unavailable")
}
func mediaMissing(w http.ResponseWriter) { fail(w, 404, "media_missing", "Media item not found") }
func (s *core) registerMedia(m *http.ServeMux) {
	s.registerMediaStore(m, newMediaLibrary(filepath.Join(dataDir, "media")))
}
func (s *core) registerMediaStore(m *http.ServeMux, l *mediaLibrary) {
	m.HandleFunc("GET /v1/media", s.protected(l.list))
	m.HandleFunc("POST /v1/media", s.protected(l.upload))
	m.HandleFunc("GET /v1/media/{id}", s.protected(l.get))
	m.HandleFunc("DELETE /v1/media/{id}", s.protected(l.remove))
}
func (l *mediaLibrary) list(w http.ResponseWriter, r *http.Request) {
	items := []mediaItem{}
	d, e := mediaDir(l.dir, false)
	if errors.Is(e, os.ErrNotExist) {
		respond(w, 200, map[string]any{"items": items})
		return
	}
	if e != nil {
		mediaUnavailable(w)
		return
	}
	defer d.Close()
	names, e := d.Readdirnames(-1)
	if e != nil {
		mediaUnavailable(w)
		return
	}
	for _, n := range names {
		if !mediaIDOK(n) {
			continue
		}
		f, e := mediaOpen(d, n, os.O_RDONLY)
		if e != nil {
			continue
		}
		v, _, e := mediaInspect(f, n, l.maxBytes)
		f.Close()
		if e == nil {
			items = append(items, v)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Title == items[j].Title {
			return items[i].ID < items[j].ID
		}
		return items[i].Title < items[j].Title
	})
	respond(w, 200, map[string]any{"items": items})
}
func (l *mediaLibrary) upload(w http.ResponseWriter, r *http.Request) {
	mt, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || mt != "audio/wav" {
		fail(w, 415, "media_type", "Expected audio/wav")
		return
	}
	title := strings.TrimSpace(r.URL.Query().Get("title"))
	if !mediaTitleOK(title) {
		fail(w, 400, "media_title", "Provide a title of 1–127 UTF-8 bytes without control characters")
		return
	}
	if r.ContentLength > l.maxBytes {
		fail(w, 413, "media_size", "WAV exceeds item limit")
		return
	}
	if !l.writer.TryLock() {
		fail(w, 429, "media_busy", "Retry after the current change")
		return
	}
	defer l.writer.Unlock()
	d, e := mediaDir(l.dir, true)
	if e != nil {
		mediaUnavailable(w)
		return
	}
	defer d.Close()
	df := int(d.Fd())
	names, e := d.Readdirnames(-1)
	if e != nil {
		mediaUnavailable(w)
		return
	}
	quota := l.quota
	count := 0
	for _, n := range names {
		if strings.HasPrefix(n, ".incoming-") && mediaIDOK(strings.TrimPrefix(n, ".incoming-")) {
			if e = syscall.Unlinkat(df, n); e != nil {
				mediaUnavailable(w)
				return
			}
			continue
		}
		if !mediaIDOK(n) {
			continue
		}
		f, e := mediaOpen(d, n, os.O_RDONLY)
		if e != nil {
			mediaUnavailable(w)
			return
		}
		st, e := f.Stat()
		f.Close()
		if e != nil {
			mediaUnavailable(w)
			return
		}
		quota -= st.Size()
		count++
	}
	quota -= mediaPrefix
	if count >= l.maxItems || quota < 44 || (r.ContentLength >= 0 && r.ContentLength > quota) {
		fail(w, 507, "media_quota", "Local media library is full")
		return
	}
	var b [16]byte
	if _, e = rand.Read(b[:]); e != nil {
		mediaUnavailable(w)
		return
	}
	id := hex.EncodeToString(b[:])
	tmp := ".incoming-" + id
	f, e := mediaOpen(d, tmp, os.O_RDWR|os.O_CREATE|os.O_EXCL)
	if e != nil {
		mediaUnavailable(w)
		return
	}
	defer f.Close()
	defer syscall.Unlinkat(df, tmp)
	var p [mediaPrefix]byte
	p[0] = byte(len(title))
	copy(p[1:], title)
	if _, e = f.Write(p[:]); e != nil {
		mediaUnavailable(w)
		return
	}
	limit := min(l.maxBytes, quota)
	n, e := io.Copy(f, io.LimitReader(r.Body, limit+1))
	if e != nil {
		fail(w, 400, "media_copy", "Could not complete upload")
		return
	}
	if n > l.maxBytes {
		fail(w, 413, "media_size", "WAV exceeds item limit")
		return
	}
	if n > quota {
		fail(w, 507, "media_quota", "Local media library is full")
		return
	}
	item, _, e := mediaInspect(f, id, l.maxBytes)
	if e != nil {
		fail(w, 422, "media_wav", "Expected complete PCM16 WAV, 8–48 kHz, mono/stereo, at most 5 minutes")
		return
	}
	if e = f.Sync(); e != nil {
		mediaUnavailable(w)
		return
	}
	if e = syscall.Renameat(df, tmp, df, id); e != nil {
		mediaUnavailable(w)
		return
	}
	if e = d.Sync(); e != nil {
		mediaUnavailable(w)
		return
	}
	w.Header().Set("Location", "/v1/media/"+id)
	respond(w, 201, item)
}
func (l *mediaLibrary) get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !mediaIDOK(id) {
		mediaMissing(w)
		return
	}
	d, e := mediaDir(l.dir, false)
	if e != nil {
		if errors.Is(e, os.ErrNotExist) {
			mediaMissing(w)
		} else {
			mediaUnavailable(w)
		}
		return
	}
	defer d.Close()
	f, e := mediaOpen(d, id, os.O_RDONLY)
	if e != nil {
		mediaMissing(w)
		return
	}
	defer f.Close()
	_, sr, e := mediaInspect(f, id, l.maxBytes)
	if e != nil {
		mediaUnavailable(w)
		return
	}
	st, e := f.Stat()
	if e != nil {
		mediaUnavailable(w)
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("ETag", `"`+id+`"`)
	http.ServeContent(w, r, id+".wav", st.ModTime(), sr)
}
func (l *mediaLibrary) remove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !mediaIDOK(id) {
		mediaMissing(w)
		return
	}
	if !l.writer.TryLock() {
		fail(w, 429, "media_busy", "Retry after the current change")
		return
	}
	defer l.writer.Unlock()
	d, e := mediaDir(l.dir, false)
	if e != nil {
		if errors.Is(e, os.ErrNotExist) {
			mediaMissing(w)
		} else {
			mediaUnavailable(w)
		}
		return
	}
	defer d.Close()
	if e = syscall.Unlinkat(int(d.Fd()), id); e != nil {
		if errors.Is(e, os.ErrNotExist) {
			mediaMissing(w)
		} else {
			mediaUnavailable(w)
		}
		return
	}
	if e = d.Sync(); e != nil {
		mediaUnavailable(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
