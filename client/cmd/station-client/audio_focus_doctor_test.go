package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestJobPrioritySort(t *testing.T) {
	jobs := []stationJob{
		{ID: "1", Operation: "radio_play"},
		{ID: "2", Operation: "volume_set"},
		{ID: "3", Operation: "say"},
		{ID: "4", Operation: "soundcloud_play"},
		{ID: "5", Operation: "status"},
	}
	sortJobsByPriority(jobs)
	if jobs[0].Operation != "say" || jobs[1].Operation != "radio_play" && jobs[1].Operation != "soundcloud_play" {
		t.Fatal(jobs)
	}
	if jobs[len(jobs)-1].Operation != "status" {
		t.Fatal(jobs)
	}
}

func TestOwnedPlayerVoicePreemptsMusic(t *testing.T) {
	p := newOwnedPlayer(t.TempDir())
	idle := true
	p.idle = func() bool { return idle }
	calls := 0
	p.startRadio = func(ctx context.Context, s *stationRadio) (func() error, error) {
		calls++
		return func() error { <-ctx.Done(); return nil }, nil
	}
	if e := p.loadRadio(context.Background(), stationRadio{ID: "test"}); e != nil {
		t.Fatal(e)
	}
	if p.preempt(context.Background(), focusPriorityVoice) != true {
		t.Fatal("voice did not preempt music")
	}
	if calls != 1 {
		t.Fatal(calls)
	}
	_ = p.preempt(context.Background(), focusPriorityMusic)
	if p.preempt(context.Background(), focusPriorityVoice) {
		t.Fatal("preempted empty player")
	}
}

type fakeInfo struct {
	name string
	mode os.FileMode
	dir  bool
}

func (f fakeInfo) Name() string       { return f.name }
func (f fakeInfo) Size() int64        { return 0 }
func (f fakeInfo) Mode() os.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.dir }
func (f fakeInfo) Sys() any           { return nil }

func TestDoctorCollectsReadOnlyChecks(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if e := os.WriteFile(cfgPath, []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	state := filepath.Join(dir, "state")
	if e := os.Mkdir(state, 0700); e != nil {
		t.Fatal(e)
	}
	files := map[string]string{
		"/proc/asound/card0/id":                "AMLAUGESOUND\n",
		"/proc/asound/card0/pcm0c/sub0/status": "closed\n",
		"/proc/asound/card0/pcm1c/sub0/status": "closed\n",
		playbackPath:                           "closed\n",
		"/sys/class/gpio/gpio414/direction":    "in\n",
		micPath:                                "1\n",
		"/proc/meminfo":                        "MemAvailable: 90000 kB\n",
	}
	e := doctorEnv{
		configPath: cfgPath,
		stateDir:   state,
		read: func(p string) (string, error) {
			if v, ok := files[p]; ok {
				return v, nil
			}
			return "", errors.New("missing")
		},
		stat: func(p string) (os.FileInfo, error) {
			if st, err := os.Stat(p); err == nil {
				return st, nil
			}
			return fakeInfo{filepath.Base(p), 0755, false}, nil
		},
		statfs: func(string) (uint64, error) { return 8192, nil },
	}
	checks := collectDoctor(e)
	if len(checks) == 0 {
		t.Fatal("no checks")
	}
	for _, c := range checks {
		if !c.OK {
			t.Fatalf("check failed: %+v", c)
		}
	}
	files["/sys/class/gpio/gpio414/value"] = "0\n"
	// The fake read uses micPath constant, not this extra map key; simulate mute instead.
	delete(files, micPath)
	checks = collectDoctor(e)
	found := false
	for _, c := range checks {
		if c.Name == "microphone" && !c.OK {
			found = true
		}
	}
	if !found {
		t.Fatal("mute was not reported")
	}
}
