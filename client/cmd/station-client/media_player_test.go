package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMediaStrictHeaderAndPath(t *testing.T) {
	b := alarmWAV()
	if _, e := inspectMedia(bytes.NewReader(b), int64(len(b))); e != nil {
		t.Fatal(e)
	}
	for _, off := range []int{0, 4, 8, 20, 22, 32, 34, 40} {
		x := append([]byte(nil), b...)
		x[off] ^= 255
		if _, e := inspectMedia(bytes.NewReader(x), int64(len(x))); e == nil {
			t.Fatalf("accepted corrupted field %d", off)
		}
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/media/"+strings.Repeat("a", 32) || r.Header.Get("Authorization") != "Bearer mock" {
			t.Error("incorrect request")
		}
		w.Header().Set("Content-Type", "audio/wav")
		http.ServeContent(w, r, "test.wav", time.Time{}, bytes.NewReader(b))
	}))
	defer s.Close()
	c := &client{cfg: config{Token: "mock"}, base: s.URL, http: s.Client()}
	if _, e := c.fetchMedia(context.Background(), "../secrets"); e == nil {
		t.Fatal("accepted path")
	}
	f, e := c.fetchMedia(context.Background(), strings.Repeat("a", 32))
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if f.pcm.rate == 0 || f.pcm.length == 0 {
		t.Fatal(f.pcm)
	}
}
