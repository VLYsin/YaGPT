package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mediaFixture() []byte {
	data := make([]byte, 44+16000)
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	for i, v := range map[int]uint16{20: 1, 22: 1, 32: 2, 34: 16} {
		binary.LittleEndian.PutUint16(data[i:], v)
	}
	binary.LittleEndian.PutUint32(data[24:], 8000)
	binary.LittleEndian.PutUint32(data[28:], 16000)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], 16000)
	return data
}
func mediaTestRequest(m http.Handler, method, path string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, bytes.NewReader(body))
	r.Header.Set("Authorization", "Bearer t")
	r.Header.Set("Content-Type", "audio/wav")
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	m.ServeHTTP(w, r)
	return w
}
func TestLocalMediaRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "media")
	s := &core{token: "t"}
	l := newMediaLibrary(dir)
	mux := http.NewServeMux()
	s.registerMediaStore(mux, l)
	req := func(method, path string, b []byte, headers map[string]string) *httptest.ResponseRecorder {
		return mediaTestRequest(mux, method, path, b, headers)
	}
	if w := req("GET", "/v1/media", nil, nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatal(w.Code, w.Body)
	}
	wav := mediaFixture()
	w := req("POST", "/v1/media?title=Тест", wav, nil)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body)
	}
	var item mediaItem
	if e := json.Unmarshal(w.Body.Bytes(), &item); e != nil {
		t.Fatal(e)
	}
	if !mediaIDOK(item.ID) || item.DurationMS != 1000 || item.SampleRate != 8000 || item.Channels != 1 || item.Title != "Тест" || item.Bytes != int64(len(wav)) {
		t.Fatal(item)
	}
	url := "/v1/media/" + item.ID
	if fi, e := os.Stat(filepath.Join(dir, item.ID)); e != nil || fi.Mode().Perm() != 0600 {
		t.Fatal(fi, e)
	}
	// Fresh service: persistence and no client-controlled path.
	mux = http.NewServeMux()
	s.registerMediaStore(mux, newMediaLibrary(dir))
	if w = req("GET", "/v1/media", nil, nil); w.Code != 200 || !strings.Contains(w.Body.String(), item.ID) {
		t.Fatal(w.Code, w.Body)
	}
	if w = req("GET", url, nil, nil); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), wav) || w.Header().Get("Content-Type") != "audio/wav" {
		t.Fatal(w.Code)
	}
	if w = req("GET", url, nil, map[string]string{"Range": "bytes=8-11"}); w.Code != 206 || w.Body.String() != "WAVE" {
		t.Fatal(w.Code, w.Body)
	}
	if w = req("HEAD", url, nil, nil); w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Length") == "" {
		t.Fatal(w.Code)
	}
	if w = req("DELETE", url, nil, nil); w.Code != 204 {
		t.Fatal(w.Code)
	}
	if w = req("GET", url, nil, nil); w.Code != 404 {
		t.Fatal(w.Code)
	}
}
func TestLocalMediaRejections(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "media")
	s := &core{token: "t"}
	l := newMediaLibrary(dir)
	m := http.NewServeMux()
	s.registerMediaStore(m, l)
	wav := mediaFixture()
	for _, tc := range []struct {
		method, path string
		data         []byte
		headers      map[string]string
		want         int
	}{
		{"GET", "/v1/media", nil, map[string]string{"Authorization": ""}, 401}, {"POST", "/v1/media", wav, nil, 400}, {"POST", "/v1/media?title=a%0Ab", wav, nil, 400}, {"POST", "/v1/media?title=x", wav, map[string]string{"Content-Type": "text/plain"}, 415}, {"POST", "/v1/media?title=x", []byte("RIFF"), nil, 422}, {"GET", "/v1/media/%2e%2e%2fother", nil, nil, 404}} {
		w := mediaTestRequest(m, tc.method, tc.path, tc.data, tc.headers)
		if w.Code != tc.want {
			t.Fatal(tc.path, w.Code, w.Body)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatal(entries)
	}
	l.maxBytes = 100
	if w := mediaTestRequest(m, "POST", "/v1/media?title=x", wav, nil); w.Code != 413 {
		t.Fatal(w.Code)
	}
	l.maxBytes = 1 << 20
	l.quota = mediaPrefix + int64(len(wav))
	if w := mediaTestRequest(m, "POST", "/v1/media?title=x", wav, nil); w.Code != 201 {
		t.Fatal(w.Code)
	}
	if w := mediaTestRequest(m, "POST", "/v1/media?title=x", wav, nil); w.Code != 507 {
		t.Fatal(w.Code)
	}
	id := strings.Repeat("a", 32)
	private := filepath.Join(base, "private")
	if e := os.WriteFile(private, []byte("private"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(private, filepath.Join(dir, id)); e != nil {
		t.Fatal(e)
	}
	if w := mediaTestRequest(m, "GET", "/v1/media/"+id, nil, nil); w.Code != 404 || strings.Contains(w.Body.String(), "private") {
		t.Fatal(w.Code)
	}
}
func TestLocalMediaBadFrames(t *testing.T) {
	for _, damage := range []func([]byte){func(b []byte) { b[4] = 0 }, func(b []byte) { b[20] = 3 }, func(b []byte) { b[22] = 0 }, func(b []byte) { b[34] = 8 }, func(b []byte) { b[28] = 0 }, func(b []byte) { b[40] = 1 }, func(b []byte) { b[36] = 'x' }} {
		wav := mediaFixture()
		damage(wav)
		if _, e := mediaWAV(bytes.NewReader(wav), int64(len(wav))); e == nil {
			t.Fatal("malformed file accepted")
		}
	}
}
func TestLocalMediaConcurrentBound(t *testing.T) {
	l := newMediaLibrary(t.TempDir())
	l.maxItems = 1
	s := &core{token: "t"}
	m := http.NewServeMux()
	s.registerMediaStore(m, l)
	ch := make(chan int, 8)
	wav := mediaFixture()
	for i := 0; i < 8; i++ {
		go func() { ch <- mediaTestRequest(m, "POST", "/v1/media?title=x", wav, nil).Code }()
	}
	ok := 0
	for i := 0; i < 8; i++ {
		switch code := <-ch; code {
		case 201:
			ok++
		case 429, 507:
		default:
			t.Fatal(code)
		}
	}
	if ok != 1 {
		t.Fatal(ok)
	}
}
func TestLocalMediaRootSymlinkAndCrashCleanup(t *testing.T) {
	b := t.TempDir()
	dir := filepath.Join(b, "media")
	outside := t.TempDir()
	l := newMediaLibrary(dir)
	s := &core{token: "t"}
	m := http.NewServeMux()
	s.registerMediaStore(m, l)
	if e := os.Symlink(outside, dir); e != nil {
		t.Fatal(e)
	}
	if w := mediaTestRequest(m, "POST", "/v1/media?title=x", mediaFixture(), nil); w.Code != 503 {
		t.Fatal(w.Code)
	}
	ents, e := os.ReadDir(outside)
	if e != nil || len(ents) != 0 {
		t.Fatal(ents, e)
	}
	if e = os.Remove(dir); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	tmp := filepath.Join(dir, ".incoming-"+strings.Repeat("0", 32))
	if e = os.WriteFile(tmp, []byte("incomplete"), 0600); e != nil {
		t.Fatal(e)
	}
	if w := mediaTestRequest(m, "POST", "/v1/media?title=x", mediaFixture(), nil); w.Code != 201 {
		t.Fatal(w.Code)
	}
	if _, e = os.Stat(tmp); !os.IsNotExist(e) {
		t.Fatal(e)
	}
}
func TestLocalMediaDurationGate(t *testing.T) {
	// Header declares 301 seconds; validator uses ReaderAt only for metadata.
	b := mediaFixture()[:44]
	n := int64(44 + 301*16000)
	binary.LittleEndian.PutUint32(b[4:], uint32(n-8))
	binary.LittleEndian.PutUint32(b[40:], uint32(n-44))
	if _, e := mediaWAV(io.NewSectionReader(bytes.NewReader(b), 0, n), n); e == nil {
		t.Fatal("duration gate failed")
	}
}
