package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRealtimeVoiceOfflinePreview(t *testing.T) {
	for _, c := range []struct {
		body   string
		status int
	}{
		{`{"profile":"chatgpt_voice_app"}`, 200}, {`{"profile":"realtime_api","voice":"cedar"}`, 200},
		{`{"profile":"chatgpt_voice_app","voice":"marin"}`, 400}, {`{"profile":"realtime_api","cookie":"x"}`, 400},
		{`{"profile":"realtime_api","voice":"other"}`, 400}, {`{"profile":"other"}`, 400}, {`{}{}`, 400}, {strings.Repeat(" ", 2049) + "{}", 400},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", strings.NewReader(c.body))
		realtimeVoicePreview(w, r)
		if w.Code != c.status {
			t.Fatalf("status %d expected %d", w.Code, c.status)
		}
		if w.Code == 200 {
			var v map[string]any
			if json.Unmarshal(w.Body.Bytes(), &v) != nil || v["preview_only"] != true || v["applied"] != false || v["audio_capture"] != false || v["network_requests"] != float64(0) {
				t.Fatal(v)
			}
		}
	}
}
