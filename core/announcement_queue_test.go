package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func announcementCore(t *testing.T) *core {
	t.Helper()
	s := testCore(t)
	s.device = &deviceGateway{cfg: deviceConfig{ID: "mini", Token: strings.Repeat("b", 64), Provider: "mock"}}
	s.jobQueue = newDeviceJobQueue(filepath.Join(t.TempDir(), "jobs.json"))
	old := jarvisTTSProvider
	jarvisTTSProvider = func() voiceSynthesizer { return &fakeSynthVoice{} }
	t.Cleanup(func() { jarvisTTSProvider = old })
	return s
}

func TestStationSpeechEndpoints(t *testing.T) {
	s := announcementCore(t)
	if w := postAudio(t, s, "stt"); w.Code != 410 || !strings.Contains(w.Body.String(), "voice_disabled") {
		t.Fatalf("standalone transcription returned %d", w.Code)
	}
	speak := func(text string) *httptest.ResponseRecorder {
		payload, _ := json.Marshal(map[string]string{"text": text})
		r := httptest.NewRequest("POST", "/device/v1/tts", strings.NewReader(string(payload)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Device-ID", s.device.cfg.ID)
		r.Header.Set("Authorization", "Bearer "+s.device.cfg.Token)
		w := httptest.NewRecorder()
		s.device.handler(s, s.handler()).ServeHTTP(w, r)
		return w
	}
	jarvisTTSProvider = func() voiceSynthesizer { return nil }
	if w := speak("тест"); w.Code != 503 || !strings.Contains(w.Body.String(), "tts_unavailable") {
		t.Fatalf("disabled TTS returned %d", w.Code)
	}
	fake := &fakeSynthVoice{}
	jarvisTTSProvider = func() voiceSynthesizer { return fake }
	if w := speak(strings.Repeat("ж", 601)); w.Code != 400 || fake.text != "" {
		t.Fatalf("invalid text reached synthesizer or returned %d", w.Code)
	}
	word := strings.Repeat("ж", 600)
	if w := speak(word); w.Code != 200 || w.Header().Get("Content-Type") != "audio/wav" || validWav(w.Body.Bytes(), false) != nil || fake.text != word {
		t.Fatalf("synthesis at supported limit returned %d", w.Code)
	}
}

func TestTTSStatusDoesNotSpeakOrProbeProvider(t *testing.T) {
	s := announcementCore(t)
	oldDir := dataDir
	dataDir = t.TempDir()
	t.Cleanup(func() { dataDir = oldDir })
	jarvisTTSProvider = jarvisSynthesizer
	for _, tc := range []struct{ env, engine string }{
		{"off", "off"}, {"gemini", "gemini_live"}, {"realtime_api", "realtime_api"}, {"unsupported-value", "off"},
	} {
		t.Setenv("YAGPT_TTS_ENGINE", tc.env)
		w := call(s, "GET", "/v1/status", "", true)
		var status struct {
			TTS struct {
				Engine     string
				Configured bool
			}
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &status) != nil || status.TTS.Engine != tc.engine || status.TTS.Configured || len(s.jobQueue.rows) > 0 {
			t.Errorf("unexpected TTS state: %d %+v", w.Code, status)
		}
	}
	fake := &fakeSynthVoice{}
	jarvisTTSProvider = func() voiceSynthesizer { return fake }
	w := call(s, "GET", "/v1/status", "", true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"configured":true`) || fake.text != "" || len(s.jobQueue.rows) > 0 {
		t.Error("status did not reflect readiness or synthesized speech")
	}
}

func TestAnnounceSingleJobAfterRestart(t *testing.T) {
	s := announcementCore(t)
	if w := call(s, "POST", "/v1/announce", `{"text":"тест"}`, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	for _, value := range []int{-1, 101} {
		if w := call(s, "POST", "/v1/announce", fmt.Sprintf(`{"text":"тест","volume":%d}`, value), true); w.Code != 400 {
			t.Fatal(w.Code)
		}
		if w := call(s, "POST", "/v1/device/jobs", fmt.Sprintf(`{"operation":"say","text":"тест","value":%d}`, value), true); w.Code != 400 {
			t.Fatal(w.Code)
		}
	}
	for _, body := range []string{`{"text":"тихо","volume":0}`, `{"text":"обычно"}`, `{"text":"тест","volume":35}`} {
		w := call(s, "POST", "/v1/announce", body, true)
		if w.Code != 200 {
			t.Fatalf("announce: %d %s", w.Code, w.Body.String())
		}
	}
	s.jobQueue = newDeviceJobQueue(s.jobQueue.path)
	r := httptest.NewRequest("GET", "/device/v1/jobs", nil)
	r.Header.Set("X-Device-ID", "mini")
	r.Header.Set("Authorization", "Bearer "+s.device.cfg.Token)
	w := httptest.NewRecorder()
	s.device.handler(s, s.handler()).ServeHTTP(w, r)
	var got struct {
		Jobs []stationJob `json:"jobs"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Jobs) != 3 {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
	for i, j := range got.Jobs {
		if j.Operation != "say" || j.VolumeTarget != "" || j.Text == "" {
			t.Fatalf("separate or malformed volume job: %+v", j)
		}
		if i == 1 && j.Value != nil || i != 1 && (j.Value == nil || *j.Value != []int{0, 0, 35}[i]) {
			t.Fatalf("wrong volume for job %d: %+v", i, j)
		}
	}
}

func TestStationQueueReloadOperationArguments(t *testing.T) {
	s := announcementCore(t)
	for _, body := range []string{
		`{"operation":"alarm_tone_set","tone":"classic"}`,
		`{"operation":"soundcloud_play","soundcloud_id":"123456789"}`,
		`{"operation":"youtube_play","youtube_id":"abcdefghijk"}`,
		`{"operation":"volume_set","volume_target":"speech","value":33}`,
	} {
		if w := call(s, "POST", "/v1/device/jobs", body, true); w.Code != http.StatusCreated {
			t.Fatalf("queue %s: %d %s", body, w.Code, w.Body.String())
		}
	}
	q := newDeviceJobQueue(s.jobQueue.path)
	if err := q.load(); err != nil {
		t.Fatalf("queue unreadable after restart: %v", err)
	}
	if len(q.rows) != 4 || q.rows[0].Tone != "classic" || q.rows[1].SoundCloudID != "123456789" || q.rows[2].YouTubeID != "abcdefghijk" || q.rows[3].VolumeTarget != "speech" {
		t.Fatal("lost job fields")
	}
	q.rows[0].VolumeTarget = "speech"
	if err := q.save(q.rows); err != nil {
		t.Fatal(err)
	}
	if err := newDeviceJobQueue(q.path).load(); err == nil {
		t.Fatal("accepted invalid persisted arguments")
	}
}

func TestAnnouncementNoCredentialsNotQueued(t *testing.T) {
	s := announcementCore(t)
	oldDir := dataDir
	dataDir = t.TempDir()
	t.Cleanup(func() { dataDir = oldDir })
	jarvisTTSProvider = jarvisSynthesizer
	for _, engine := range []string{"off", "gemini_live", "realtime_api"} {
		t.Setenv("YAGPT_TTS_ENGINE", engine)
		w := call(s, "POST", "/v1/announce", `{"text":"тест"}`, true)
		if w.Code != 503 || !strings.Contains(w.Body.String(), "tts_unavailable") || len(s.jobQueue.rows) > 0 {
			t.Fatalf("engine=%s status=%d jobs=%d", engine, w.Code, len(s.jobQueue.rows))
		}
	}
}
