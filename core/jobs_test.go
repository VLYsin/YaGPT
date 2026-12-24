package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStationJobValidation(t *testing.T) {
	v := func(i int) *int { return &i }
	for _, p := range []jobRequest{{Operation: "shell"}, {Operation: "volume_up", Value: v(4)}, {Operation: "volume_set", Value: v(101)}, {Operation: "volume_set"}, {Operation: "say", Text: "bad\nline"}, {Operation: "media_play", MediaID: "../../path"}, {Operation: "status", Text: "extra"}, {Operation: "volume_get", TTL: v(0)}} {
		if p.valid() {
			t.Errorf("accepted malformed job: %+v", p)
		}
	}
}
func TestStationJobsLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.json")
	q := newDeviceJobQueue(path)
	now := time.Now().UTC()
	q.now = func() time.Time { return now }
	s := &core{token: "test", device: &deviceGateway{cfg: deviceConfig{ID: "mini"}}}
	m := http.NewServeMux()
	s.registerJobs(m, q)
	req := func(method, path, body, id string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if strings.HasPrefix(path, "/device/") {
			if !q.handleDeviceJobs(w, r, id) {
				t.Fatal("route missed")
			}
		} else {
			if id == "admin" {
				r.Header.Set("Authorization", "Bearer test")
			}
			m.ServeHTTP(w, r)
		}
		return w
	}
	check := func(w *httptest.ResponseRecorder, code int) {
		t.Helper()
		if w.Code != code {
			t.Fatalf("want %d: %d %s", code, w.Code, w.Body)
		}
	}
	create := func() string {
		w := req("POST", "/v1/device/jobs", `{"operation":"volume_set","value":0,"ttl_seconds":15}`, "admin")
		check(w, 201)
		var j stationJob
		if json.Unmarshal(w.Body.Bytes(), &j) != nil || !jobHex(j.ID) {
			t.Fatal("bad create")
		}
		return j.ID
	}
	check(req("GET", "/v1/device/jobs", "", "station"), 401)
	check(req("POST", "/v1/device/jobs", `{"operation":"status","unknown":true}`, "admin"), 400)
	id := create()
	st, e := os.Stat(path)
	if e != nil || st.Mode().Perm() != 0600 {
		t.Fatal("permissions")
	}
	ack := "/device/v1/jobs/" + id + "/ack"
	if strings.Contains(req("GET", "/device/v1/jobs", "", "other").Body.String(), id) {
		t.Fatal("cross-device disclosure")
	}
	check(req("POST", ack, `{"status":"completed"}`, "other"), 404)
	check(req("POST", ack, `{"status":"busy"}`, "mini"), 200)
	if strings.Contains(req("GET", "/device/v1/jobs", "", "mini").Body.String(), id) {
		t.Fatal("busy delivery")
	}
	now = now.Add(6 * time.Second)
	if !strings.Contains(req("GET", "/device/v1/jobs", "", "mini").Body.String(), id) {
		t.Fatal("busy not redelivered")
	}
	check(req("POST", ack, `{"status":"completed","message":"OK"}`, "mini"), 200)
	q = newDeviceJobQueue(path)
	m = http.NewServeMux()
	s.registerJobs(m, q)
	q.now = func() time.Time { return now }
	check(req("POST", ack, `{"status":"completed"}`, "mini"), 200)
	check(req("POST", ack, `{"status":"failed"}`, "mini"), 409)
	if strings.Contains(req("GET", "/device/v1/jobs", "", "mini").Body.String(), id) {
		t.Fatal("terminal delivered again")
	}
	exp := create()
	now = now.Add(15 * time.Second)
	check(req("POST", "/device/v1/jobs/"+exp+"/ack", `{"status":"completed"}`, "mini"), 410)
	if !strings.Contains(req("GET", "/v1/device/jobs/"+exp, "", "admin").Body.String(), "expired") {
		t.Fatal("expired state absent")
	}
}
func TestStationJobsConcurrentCap(t *testing.T) {
	q := newDeviceJobQueue(filepath.Join(t.TempDir(), "jobs.json"))
	s := &core{token: "t", device: &deviceGateway{cfg: deviceConfig{ID: "mini"}}}
	m := http.NewServeMux()
	s.registerJobs(m, q)
	var wg sync.WaitGroup
	results := make(chan int, 48)
	for range 48 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", "/v1/device/jobs", strings.NewReader(`{"operation":"status"}`))
			r.Header.Set("Authorization", "Bearer t")
			m.ServeHTTP(w, r)
			results <- w.Code
		}()
	}
	wg.Wait()
	close(results)
	counts := map[int]int{}
	for n := range results {
		counts[n]++
	}
	if counts[201] != pendingCap || counts[429] != 48-pendingCap {
		t.Fatal(counts)
	}
}
func TestStationJobsFailClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.json")
	if e := os.WriteFile(path, []byte("broken"), 0600); e != nil {
		t.Fatal(e)
	}
	q := newDeviceJobQueue(path)
	w := httptest.NewRecorder()
	q.list(w, "mini", true)
	if w.Code != 503 {
		t.Fatal(w.Code)
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != "broken" {
		t.Fatal(fmt.Sprintf("mutated: %s", raw))
	}
}
