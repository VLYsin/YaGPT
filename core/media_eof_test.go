package main

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPlaybackEOFScopedAndIdempotent(t *testing.T) {
	now := time.Now().UTC()
	id := strings.Repeat("a", 32)
	mid := strings.Repeat("b", 32)
	p := filepath.Join(t.TempDir(), "jobs.json")
	q := newDeviceJobQueue(p)
	q.now = func() time.Time { return now }
	q.events = &eventStore{}
	j := stationJob{ID: id, DeviceID: "station", Status: "queued", Operation: "media_play", MediaID: mid, Created: now.Add(-time.Minute), Expires: now.Add(time.Minute)}
	if e := q.save([]stationJob{j}); e != nil {
		t.Fatal(e)
	}
	post := func(q *deviceJobQueue, who, m string, at time.Time) int {
		raw, _ := json.Marshal(map[string]any{"outcome": "eof", "media_id": m, "finished_at": at})
		w := httptest.NewRecorder()
		if !q.handlePlaybackEOF(w, httptest.NewRequest("POST", "/device/v1/jobs/"+id+"/playback", strings.NewReader(string(raw))), who) {
			t.Error("route unhandled")
		}
		return w.Code
	}
	if n := post(q, "other", mid, now); n != 404 {
		t.Fatal(n)
	}
	if n := post(q, "station", strings.Repeat("c", 32), now); n != 404 {
		t.Fatal(n)
	}
	if n := post(q, "station", mid, now); n != 409 {
		t.Fatal(n)
	}
	j.Status = "completed"
	if e := q.save([]stationJob{j}); e != nil {
		t.Fatal(e)
	}
	if n := post(q, "station", mid, now.Add(-2*time.Hour)); n != 410 {
		t.Fatal(n)
	}
	if n := post(q, "station", mid, now.Add(time.Hour)); n != 410 {
		t.Fatal(n)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if n := post(q, "station", mid, now); n != 204 {
				t.Errorf("%d", n)
			}
		}()
	}
	wg.Wait()
	if len(q.rows) != 1 || q.events.page(0, 20).Stats["playback.ok"] != 1 {
		t.Fatal("duplicate completion or enqueued job")
	}
	q = newDeviceJobQueue(p)
	if n := post(q, "station", mid, now); n != 204 {
		t.Fatal(n)
	}
	if n := post(q, "station", mid, now.Add(time.Second)); n != 410 {
		t.Fatal(n)
	}
	if len(q.rows) != 1 || !q.rows[0].PlaybackFinishedAt.Equal(now) {
		t.Fatal("persisted receipt lost")
	}
	j.Operation = "radio_play"
	j.RadioID = "jazz"
	j.MediaID = ""
	if e := q.save([]stationJob{j}); e != nil {
		t.Fatal(e)
	}
	if n := post(q, "station", mid, now); n != 404 {
		t.Fatal(n)
	}
}
