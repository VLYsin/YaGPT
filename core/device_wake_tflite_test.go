package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestWakeRecognizeTargetSelectsTFLite(t *testing.T) {
	old := dataDir
	dir := t.TempDir()
	dataDir = dir
	defer func() { dataDir = old }()
	if got := wakeRecognizeTarget(); got != wakeASRURL {
		t.Fatalf("default target = %q", got)
	}
	cfg := defaultComponents()
	cfg.Wake.Engine = "local_tflite"
	st := &componentStore{path: filepath.Join(dir, "components.json")}
	if err := st.save(cfg); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	t.Setenv("YAGPT_WAKE_TFLITE_URL", srv.URL+"/recognize")
	if got := wakeRecognizeTarget(); got != srv.URL+"/recognize" {
		t.Fatalf("tflite target = %q", got)
	}
	if _, err := os.Stat(st.path); err != nil {
		t.Fatal(err)
	}
}
