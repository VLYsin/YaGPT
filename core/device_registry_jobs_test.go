package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRegistryTargetJobs(t *testing.T) {
	dir := t.TempDir()
	a, b := strings.Repeat("c", 64), strings.Repeat("d", 64)
	s := &core{token: strings.Repeat("a", 64), device: &deviceGateway{cfg: deviceConfig{ID: "first", Token: strings.Repeat("b", 64)}}, jobQueue: newDeviceJobQueue(filepath.Join(dir, "jobs"))}
	reg, e := openDeviceRegistry(filepath.Join(dir, "registry"), s)
	if e != nil {
		t.Fatal(e)
	}
	for id, k := range map[string]string{"two": a, "three": b} {
		reg.records = append(reg.records, extraRecord{ID: id, Digest: tokenDigest(k)})
		reg.runtime[id] = new(extraRuntime)
	}
	m := http.NewServeMux()
	reg.registerAdmin(m)
	reg.registerTargetJobs(m)
	dev := reg.handler(nil)
	send := func(h http.Handler, m, path, id, key, body string, want int) string {
		r := httptest.NewRequest(m, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("X-Device-ID", id)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s => %d (want %d): %s", m, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	base := "/v1/device-registry/two/jobs"
	other := "/v1/device-registry/three/jobs"
	send(m, "POST", base, "", a, `{"operation":"status"}`, 401)
	for _, op := range []string{"say", "radio_play", "media_play", "listen", "listen_cancel", "playback_resume", "playback_pause"} {
		send(m, "POST", base, "", s.token, `{"operation":"`+op+`"}`, 400)
	}
	for _, bad := range []string{`{"operation":"status","text":"hello"}`, `{"operation":"volume_set","value":-1}`, `{"operation":"volume_get","device_id":"three"}`} {
		send(m, "POST", base, "", s.token, bad, 400)
	}
	j := stationJob{}
	if e := json.Unmarshal([]byte(send(m, "POST", base, "", s.token, `{"operation":"volume_set","value":37}`, 201)), &j); e != nil || j.DeviceID != "two" || !jobHex(j.ID) {
		t.Fatal(j, e)
	}
	send(m, "GET", base+"/"+j.ID, "", s.token, "", 200)
	send(m, "GET", other+"/"+j.ID, "", s.token, "", 404)
	if strings.Contains(send(m, "GET", other, "", s.token, "", 200), j.ID) {
		t.Fatal("cross station list leak")
	}
	if strings.Contains(send(dev, "GET", "/device/v1/jobs", "three", b, "", 200), j.ID) {
		t.Fatal("cross station poll leak")
	}
	send(dev, "POST", "/device/v1/jobs/"+j.ID+"/ack", "three", b, `{"status":"completed"}`, 404)
	send(dev, "POST", "/device/v1/jobs/"+j.ID+"/ack", "two", a, `{"status":"completed"}`, 200)
	s.jobQueue = newDeviceJobQueue(filepath.Join(dir, "jobs"))
	if !strings.Contains(send(m, "GET", base+"/"+j.ID, "", s.token, "", 200), "completed") {
		t.Fatal("receipt lost after reload")
	}
	send(m, "DELETE", "/v1/device-registry/two", "", s.token, "", 204)
	send(m, "POST", base, "", s.token, `{"operation":"status"}`, 404)
	send(m, "GET", base, "", s.token, "", 404)
	send(m, "GET", base+"/"+j.ID, "", s.token, "", 404)
	send(dev, "GET", "/device/v1/jobs", "two", a, "", 401)
	send(m, "POST", "/v1/device-registry/first/jobs", "", s.token, `{"operation":"status"}`, 404)
}

func TestSecondaryHistoryFairEviction(t *testing.T) {
	now := time.Unix(100000, 0)
	rows := make([]stationJob, jobCap)
	for i := range rows {
		rows[i] = stationJob{DeviceID: "primary", Status: "completed", Operation: "status", Created: now.Add(-3 * time.Hour), Expires: now.Add(-2 * time.Hour)}
	}
	if i := secondaryEviction(rows, "secondary", now); i != 0 {
		t.Fatal(i)
	}
	rows[0].Expires = now.Add(time.Hour)
	rows[1].Operation = "media_play"
	rows[1].Expires = now.Add(-time.Minute)
	if i := secondaryEviction(rows, "secondary", now); i != 2 {
		t.Fatal(i)
	}
	rows[4].DeviceID = "secondary"
	if i := secondaryEviction(rows, "secondary", now); i != 4 {
		t.Fatal(i)
	}
	for i := range rows {
		rows[i].Expires = now.Add(time.Second)
	}
	if i := secondaryEviction(rows, "secondary", now); i != -1 {
		t.Fatal(i)
	}
}
