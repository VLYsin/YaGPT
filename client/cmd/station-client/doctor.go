package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

type doctorCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

type doctorEnv struct {
	configPath string
	stateDir   string
	read       func(string) (string, error)
	stat       func(string) (os.FileInfo, error)
	statfs     func(string) (uint64, error)
	lookup     func(string) string
}

func defaultDoctorEnv(cfg config, path string) doctorEnv {
	return doctorEnv{
		configPath: path,
		stateDir:   cfg.StateDir,
		read: func(p string) (string, error) {
			b, e := os.ReadFile(p)
			return string(b), e
		},
		stat: os.Stat,
		statfs: func(p string) (uint64, error) {
			var st syscall.Statfs_t
			if e := syscall.Statfs(p, &st); e != nil {
				return 0, e
			}
			return st.Bavail * uint64(st.Bsize) / 1024, nil
		},
		lookup: func(name string) string {
			p, _ := exec.LookPath(name)
			return p
		},
	}
}

func doctorCheckFile(e doctorEnv, name, path string, wantExec bool) doctorCheck {
	st, err := e.stat(path)
	if err != nil {
		return doctorCheck{name, false, path + ": недоступен"}
	}
	if !st.Mode().IsRegular() {
		return doctorCheck{name, false, path + ": не обычный файл"}
	}
	if wantExec && st.Mode().Perm()&0111 == 0 {
		return doctorCheck{name, false, path + ": нет права на запуск"}
	}
	return doctorCheck{name, true, path}
}

func collectDoctor(e doctorEnv) []doctorCheck {
	out := []doctorCheck{}
	if st, err := e.stat(e.configPath); err != nil {
		out = append(out, doctorCheck{"config", false, "конфиг недоступен"})
	} else if !st.Mode().IsRegular() || st.Mode().Perm() != 0600 {
		out = append(out, doctorCheck{"config", false, "нужны права 0600 и обычный файл"})
	} else {
		out = append(out, doctorCheck{"config", true, "права 0600"})
	}
	if st, err := e.stat(e.stateDir); err != nil {
		out = append(out, doctorCheck{"state_dir", false, "каталог состояния недоступен"})
	} else if !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		out = append(out, doctorCheck{"state_dir", false, "ожидается каталог без доступа группе/другим"})
	} else {
		out = append(out, doctorCheck{"state_dir", true, "каталог доступен"})
	}
	for _, b := range []struct{ name, path string }{
		{"amixer", "/usr/bin/amixer"},
		{"arecord", "/usr/bin/arecord"},
		{"display", "/data/opt/bin/yagpt-station-display"},
		{"quasar_decoder", "/system/vendor/quasar/maind"},
	} {
		out = append(out, doctorCheckFile(e, b.name, b.path, true))
	}
	if s, err := e.read("/proc/asound/card0/id"); err != nil || strings.TrimSpace(s) != "AMLAUGESOUND" {
		out = append(out, doctorCheck{"alsa_card", false, "ожидается AMLAUGESOUND"})
	} else {
		out = append(out, doctorCheck{"alsa_card", true, "AMLAUGESOUND"})
	}
	for _, p := range []struct{ name, path string }{
		{"pcm0c", "/proc/asound/card0/pcm0c/sub0/status"},
		{"pcm1c", "/proc/asound/card0/pcm1c/sub0/status"},
		{"pcm0p", playbackPath},
	} {
		s, err := e.read(p.path)
		if err != nil || strings.TrimSpace(s) != "closed" {
			out = append(out, doctorCheck{p.name, false, "устройство занято или статус недоступен"})
		} else {
			out = append(out, doctorCheck{p.name, true, "closed"})
		}
	}
	dir, err := e.read("/sys/class/gpio/gpio414/direction")
	mute, merr := e.read(micPath)
	if err != nil || merr != nil || strings.TrimSpace(dir) != "in" || strings.TrimSpace(mute) != "1" {
		out = append(out, doctorCheck{"microphone", false, "mute активен или GPIO недоступен"})
	} else {
		out = append(out, doctorCheck{"microphone", true, "разрешён"})
	}
	if avail, err := e.statfs(e.stateDir); err != nil || avail < 1024 {
		out = append(out, doctorCheck{"state_space", false, "меньше 1 МиБ свободно или недоступно"})
	} else {
		out = append(out, doctorCheck{"state_space", true, fmt.Sprintf("%d КиБ свободно", avail)})
	}
	if mem, err := e.read("/proc/meminfo"); err != nil {
		out = append(out, doctorCheck{"memory", false, "meminfo недоступен"})
	} else {
		ok := false
		for _, line := range strings.Split(mem, "\n") {
			f := strings.Fields(line)
			if len(f) >= 2 && f[0] == "MemAvailable:" {
				var n uint64
				if _, er := fmt.Sscan(f[1], &n); er == nil && n >= 20*1024 {
					ok = true
				}
				break
			}
		}
		if ok {
			out = append(out, doctorCheck{"memory", true, "не менее 20 МиБ доступно"})
		} else {
			out = append(out, doctorCheck{"memory", false, "меньше 20 МиБ доступно"})
		}
	}
	return out
}

func runDoctor(path string, args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "JSON output")
	cfg, e := loadConfig(path)
	if e != nil {
		cfg = config{StateDir: filepath.Join(filepath.Dir(path), "state")}
	}
	if e = fs.Parse(args); e != nil {
		return e
	}
	checks := collectDoctor(defaultDoctorEnv(cfg, path))
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(checks)
	}
	bad := 0
	for _, c := range checks {
		mark := "OK"
		if !c.OK {
			mark = "FAIL"
			bad++
		}
		fmt.Printf("%-16s %s  %s\n", c.Name, mark, c.Detail)
	}
	if bad > 0 {
		return fmt.Errorf("диагностика: %d проверок не прошло", bad)
	}
	return nil
}
