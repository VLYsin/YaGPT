package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestJobRunnerUncertainACKSurvivesRestart(t *testing.T) {
	id := strings.Repeat("a", 32)
	j := stationJob{ID: id, DeviceID: "mini", Operation: "status", Status: "queued", Expires: time.Now().Add(time.Minute)}
	var calls, acks atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Header.Get("Authorization") != "Bearer test" || q.Header.Get("X-Device-ID") != "mini" {
			t.Error("wrong credential envelope")
		}
		switch q.URL.Path {
		case "/jobs":
			json.NewEncoder(w).Encode(map[string]any{"jobs": []stationJob{j, j}})
		case "/jobs/" + id + "/ack":
			var got stationJobAck
			json.NewDecoder(q.Body).Decode(&got)
			if got.Status != "completed" {
				t.Errorf("ack %+v", got)
			}
			if acks.Add(1) == 1 {
				w.WriteHeader(503)
			}
		default:
			t.Errorf("unexpected path %s", q.URL.Path)
		}
	}))
	defer srv.Close()
	c := &client{cfg: config{ID: "mini", StateDir: t.TempDir(), Token: "test"}, http: srv.Client(), base: srv.URL}
	for i := 0; i < 3; i++ {
		r, e := newJobRunner(context.Background(), c)
		if e != nil {
			t.Fatal(e)
		}
		r.execute = func(context.Context, stationJob) (string, error) { calls.Add(1); return "OK", nil }
		e = r.step(context.Background())
		if (i == 0) != (e != nil) {
			t.Fatalf("step %d: %v", i, e)
		}
	}
	if calls.Load() != 1 || acks.Load() != 2 {
		t.Fatalf("calls=%d acks=%d", calls.Load(), acks.Load())
	}
}
func TestJobRunnerExpiredForeignMaliciousAndBusy(t *testing.T) {
	jobs := []stationJob{{ID: strings.Repeat("b", 32), DeviceID: "mini", Status: "queued", Expires: time.Now().Add(time.Minute)}}
	for i := 0; i < 3; i++ {
		j := jobs[0]
		j.ID = strings.Repeat(string(byte('c'+i)), 32)
		switch i {
		case 0:
			j.DeviceID = "other"
		case 1:
			j.Expires = time.Now().Add(-time.Minute)
		case 2:
			j.ID = "../wrong"
		}
		jobs = append(jobs, j)
	}
	var acks atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Method == "GET" {
			json.NewEncoder(w).Encode(map[string]any{"jobs": jobs})
			return
		}
		var ack stationJobAck
		json.NewDecoder(q.Body).Decode(&ack)
		if ack.Status != "busy" {
			t.Error(ack)
		}
		acks.Add(1)
	}))
	defer s.Close()
	c := &client{cfg: config{ID: "mini", StateDir: t.TempDir()}, http: s.Client(), base: s.URL}
	r, e := newJobRunner(context.Background(), c)
	if e != nil {
		t.Fatal(e)
	}
	r.execute = func(context.Context, stationJob) (string, error) { return "", errPlayerBusy }
	for i := 0; i < 2; i++ {
		if e = r.step(context.Background()); e != nil {
			t.Fatal(e)
		}
	}
	if len(r.receipts) != 0 || acks.Load() != 2 {
		t.Fatalf("got %d %d", len(r.receipts), acks.Load())
	}
}
func TestJobRunnerCorruptReceiptFailsClosed(t *testing.T) {
	d := t.TempDir()
	if e := os.WriteFile(filepath.Join(d, "job-receipts.json"), []byte("{"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := newJobRunner(context.Background(), &client{cfg: config{StateDir: d}}); e == nil {
		t.Fatal("corrupt journal ignored")
	}
}
func TestOwnedPlaybackPauseReleasesLockAndResumeChecksIdle(t *testing.T) {
	d := t.TempDir()
	f, e := os.CreateTemp(d, "pcm*")
	if e != nil {
		t.Fatal(e)
	}
	p := newOwnedPlayer(d)
	var idle atomic.Bool
	idle.Store(true)
	p.idle = idle.Load
	var starts atomic.Int32
	p.start = func(ctx context.Context, _ *mediaFile, _ int64) (func() error, error) {
		starts.Add(1)
		return func() error { <-ctx.Done(); return nil }, nil
	}
	if e = p.load(context.Background(), &mediaFile{f, mediaPCM{44, 960000, 16000, 1}}); e != nil {
		t.Fatal(e)
	}
	if _, e := audioLock(d); e == nil {
		t.Fatal("lock not held")
	}
	if _, e = p.control(context.Background(), "playback_pause"); e != nil {
		t.Fatal(e)
	}
	unlock, e := audioLock(d)
	if e != nil {
		t.Fatal(e)
	}
	unlock()
	idle.Store(false)
	if _, e = p.control(context.Background(), "playback_resume"); !errors.Is(e, errPlayerBusy) {
		t.Fatal(e)
	}
	idle.Store(true)
	if _, e = p.control(context.Background(), "playback_resume"); e != nil {
		t.Fatal(e)
	}
	if _, e = p.control(context.Background(), "playback_stop"); e != nil {
		t.Fatal(e)
	}
	if starts.Load() != 2 {
		t.Fatal(starts.Load())
	}
	if msg, e := p.control(context.Background(), "playback_stop"); e != nil || msg != "Активного проигрывания YaGPT нет." {
		t.Fatal(msg, e)
	}
}
func TestLocalSocketStrictOwnerControl(t *testing.T) {
	d := t.TempDir()
	if e := os.Chmod(d, 0700); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	p := newOwnedPlayer(d)
	closeSock, e := ownedControlListener(ctx, d, p)
	if e != nil {
		t.Fatal(e)
	}
	defer closeSock()
	if msg, e := controlOwnedPlayback(ctx, d, "playback_status"); e != nil || msg != "Активного проигрывания YaGPT нет." {
		t.Fatal(msg, e)
	}
	if _, e := controlOwnedPlayback(ctx, d, "killall"); e == nil {
		t.Fatal("arbitrary command accepted")
	}
	if msg, e := controlOwnedPlayback(ctx, d, "playback_stop"); e != nil || msg != "Активного проигрывания YaGPT нет." {
		t.Fatal(msg, e)
	}
	if e = os.Chmod(d, 0755); e != nil {
		t.Fatal(e)
	}
	if _, e := controlOwnedPlayback(ctx, d, "playback_status"); e == nil {
		t.Fatal("accepted nonprivate directory")
	}
}

func TestFreshListenOnly(t *testing.T) {
	now := time.Now()
	r := &jobRunner{onlineSince: now.Add(-time.Second)}
	calls := 0
	r.trigger = func(_ context.Context, s string) error {
		calls++
		if s != "listen" {
			t.Fatal(s)
		}
		return nil
	}
	j := stationJob{Operation: "listen", Created: now, Expires: now.Add(8 * time.Second)}
	if _, e := r.perform(context.Background(), j); e != nil {
		t.Fatal(e)
	}
	for _, v := range []stationJob{{Operation: "listen", Created: now.Add(-2 * time.Second), Expires: j.Expires}, {Operation: "listen", Created: now, Expires: now.Add(11 * time.Second)}, {Operation: "listen", Created: now.Add(time.Hour), Expires: now.Add(2 * time.Hour)}} {
		if _, e := r.perform(context.Background(), v); e == nil {
			t.Fatal(v)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}
func TestReceiptWindowProgress(t *testing.T) {
	r := &jobRunner{receipts: map[string]jobReceipt{"pending": {Expires: time.Now()}}}
	for i := 0; i < 513; i++ {
		if !r.makeRoom() {
			t.Fatal(i)
		}
		r.receipts[fmt.Sprint(i)] = jobReceipt{Settled: true, Expires: time.Now().Add(time.Hour)}
	}
	if _, ok := r.receipts["pending"]; !ok || len(r.receipts) != 256 {
		t.Fatal("unsettled receipt lost or unbounded")
	}
	for id, v := range r.receipts {
		v.Settled = false
		r.receipts[id] = v
	}
	if r.makeRoom() {
		t.Fatal("evicted pending")
	}
}

func TestLongPollClientFreshFirstBatchAndReconnect(t *testing.T) {
	var n atomic.Int32
	var triggered atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Method != "GET" {
			return
		}
		i := n.Add(1)
		wantWait := i == 2 || i == 3
		if (q.URL.Query().Get("wait_ms") == "10000") != wantWait {
			t.Errorf("poll %d: %s", i, q.URL)
		}
		if i == 3 {
			http.Error(w, "offline", 503)
			return
		}
		var jobs []stationJob
		if i == 1 || i == 4 {
			created := time.Now()
			if i == 4 {
				created = created.Add(-time.Second)
			}
			jobs = []stationJob{{ID: fmt.Sprintf("%032x", i), DeviceID: "mini", Operation: "listen", Status: "queued", Created: created, Expires: created.Add(8 * time.Second)}}
		}
		json.NewEncoder(w).Encode(map[string]any{"jobs": jobs})
	}))
	defer srv.Close()
	ctx := context.Background()
	r, e := newJobRunner(ctx, &client{cfg: config{ID: "mini", StateDir: t.TempDir()}, http: srv.Client(), base: srv.URL})
	if e != nil {
		t.Fatal(e)
	}
	r.trigger = func(context.Context, string) error { triggered.Add(1); return nil }
	for i := 1; i <= 4; i++ {
		e = r.step(ctx)
		if (i == 3) != (e != nil) {
			t.Fatalf("step %d: %v", i, e)
		}
		if i == 2 && r.nextPoll != 3*time.Second {
			t.Fatal("old server must not busy-poll")
		}
	}
	if triggered.Load() != 1 {
		t.Errorf("fresh action lost or stale action replayed: %d", triggered.Load())
	}
}
