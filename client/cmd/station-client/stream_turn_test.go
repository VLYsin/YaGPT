package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type streamTestRT func(*http.Request) (*http.Response, error)

func (f streamTestRT) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func streamTestAudio(i int, b []byte) string {
	j, _ := json.Marshal(map[string]any{"index": i, "wav": b})
	return "event: audio\ndata: " + string(j) + "\n\n"
}
func TestStationStreamEvents(t *testing.T) {
	b := alarmWAV()
	a := streamTestAudio(0, b)
	end := "event: completed\ndata: {\"chunks\":1}\n\n"
	stereo := append([]byte(nil), b...)
	stereo[22] = 2
	for _, tc := range []struct {
		name, wire string
		want       int
		ok         bool
	}{
		{"ok", a + end, 1, true}, {"missing terminal", a, 1, false}, {"truncated", a[:len(a)-1], 0, false}, {"bad count", a + strings.Replace(end, "1", "2", 1), 1, false}, {"out of order", streamTestAudio(1, b), 0, false}, {"stereo", streamTestAudio(0, stereo), 0, false}, {"server abort", a + "event: error\ndata: {\"code\":\"voice_stream_failed\",\"chunks\":1}\n\n", 1, false}, {"unknown field", strings.Replace(a, "\"index\":", "\"bad\":", 1), 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writes := 0
			n, e := readTurnEvents(context.Background(), strings.NewReader(tc.wire), func() bool { return true }, func(context.Context, []byte) error { writes++; return nil })
			if n != tc.want || writes != tc.want || (e == nil) != tc.ok {
				t.Fatal(n, writes, e)
			}
		})
	}
}
func TestStationStreamTransportMuteNoRetry(t *testing.T) {
	var active atomic.Bool
	active.Store(true)
	calls := 0
	c := &client{cfg: config{ID: "test", Token: "secret"}, base: "https://synthetic.invalid/device/v1"}
	c.http = &http.Client{Transport: streamTestRT(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/device/v1/turn-stream" || r.Header.Get("Authorization") != "Bearer secret" || r.Header.Get("X-Device-ID") != "test" {
			return nil, fmt.Errorf("bad request")
		}
		b, p := io.Pipe()
		go func() {
			defer p.Close()
			_, _ = io.WriteString(p, streamTestAudio(0, alarmWAV()))
			<-r.Context().Done()
			_ = p.CloseWithError(context.Canceled)
		}()
		return &http.Response{StatusCode: 200, Body: b, Header: http.Header{"Content-Type": {"text/event-stream"}}}, nil
	})}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	n, e := c.streamTurn(ctx, alarmWAV(), "", active.Load, func(context.Context, []byte) error { active.Store(false); return nil })
	if e == nil || n != 1 || calls != 1 || ctx.Err() != nil {
		t.Fatal(n, calls, e)
	}
}

func TestStationStreamBudgetsAndRateChange(t *testing.T) {
	b := alarmWAV()
	makeWav := func(size int) []byte {
		w := make([]byte, size)
		copy(w, b)
		binary.LittleEndian.PutUint32(w[4:], uint32(size-8))
		binary.LittleEndian.PutUint32(w[40:], uint32(size-44))
		return w
	}
	other := append([]byte(nil), b...)
	binary.LittleEndian.PutUint32(other[24:], 22050)
	binary.LittleEndian.PutUint32(other[28:], 44100)
	run := func(name string, frames [][]byte, want int) {
		t.Run(name, func(t *testing.T) {
			rs := make([]io.Reader, 0, len(frames))
			for i, w := range frames {
				rs = append(rs, strings.NewReader(streamTestAudio(i, w)))
			}
			n, e := readTurnEvents(context.Background(), io.MultiReader(rs...), func() bool { return true }, func(context.Context, []byte) error { return nil })
			if n != want || e == nil {
				t.Fatal(n, e)
			}
		})
	}
	frames := make([][]byte, 17)
	for i := range frames {
		frames[i] = b
	}
	run("max-events", frames, 16)
	full := makeWav(2 << 20)
	run("max-total", [][]byte{full, full, full, b}, 3)
	run("max-per-chunk", [][]byte{makeWav((2 << 20) + 2)}, 0)
	run("rate-changed", [][]byte{b, other}, 1)
}
