// yagpt-doctor: local, read-only operations diagnostics. Never emit raw process/API output.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

type check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}
type report struct {
	Schema int     `json:"schema"`
	OK     bool    `json:"ok"`
	Checks []check `json:"checks"`
}

func (r *report) add(n string, ok bool, detail string) {
	r.Checks = append(r.Checks, check{n, ok, detail})
	if !ok {
		r.OK = false
	}
}
func command(name string, args ...string) (string, bool) {
	ctx, c := context.WithTimeout(context.Background(), 7*time.Second)
	defer c()
	cmd := exec.CommandContext(ctx, name, args...)
	b, err := cmd.Output()
	return strings.TrimSpace(string(b)), err == nil
}
func safeFile(path string) bool {
	i, e := os.Lstat(path)
	if e != nil || !i.Mode().IsRegular() || i.Mode().Perm() != 0600 {
		return false
	}
	st, ok := i.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid()
}

var sem = regexp.MustCompile(`^[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}$`)

type port struct{ HostIP, HostPort string }

func portsOK(p map[string][]port) bool {
	if len(p["8080/tcp"]) != 1 || len(p["8443/tcp"]) != 1 {
		return false
	}
	for k, bindings := range p {
		for _, v := range bindings {
			a := net.ParseIP(v.HostIP)
			if a == nil {
				return false
			}
			switch k {
			case "8080/tcp":
				if !a.IsLoopback() || v.HostPort != "18780" {
					return false
				}
			case "1455/tcp":
				if !a.IsLoopback() || v.HostPort != "1455" {
					return false
				}
			case "8443/tcp":
				if !a.IsPrivate() || a.IsLoopback() || v.HostPort != "18781" {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}

var image = regexp.MustCompile(`^ya-chatgpt-core:([0-9]+\.[0-9]+\.[0-9]+)$`)

func inspect(r *report) string {
	s, ok := command("docker", "inspect", "--type", "container", "--format", `{{.State.Health.Status}} {{.Config.Image}} {{.HostConfig.Memory}} {{.HostConfig.NanoCpus}} {{.HostConfig.PidsLimit}} {{.HostConfig.ReadonlyRootfs}} {{json .NetworkSettings.Ports}}`, "ya-chatgpt-core")
	var health, img string
	var mem, cpu, pids int64
	var ro bool
	var bindings map[string][]port
	f := strings.SplitN(s, " ", 7)
	if !ok || len(f) != 7 {
		r.add("docker", false, "нет данных контейнера")
		return ""
	}
	_, e := fmt.Sscan(strings.Join(f[:6], " "), &health, &img, &mem, &cpu, &pids, &ro)
	version := image.FindStringSubmatch(img)
	if len(version) != 2 {
		version = []string{"", ""}
	}
	r.add("docker.health", e == nil && health == "healthy" && version[1] != "", "сборка "+version[1])
	r.add("docker.limits", mem > 0 && cpu > 0 && pids > 0 && ro, fmt.Sprintf("RAM %d MiB, CPU %.2f, PID %d, rootfs RO %t", mem>>20, float64(cpu)/1e9, pids, ro))
	r.add("docker.ports", json.Unmarshal([]byte(f[6]), &bindings) == nil && portsOK(bindings), "админ-интерфейс и OAuth локальны; TLS устройства в LAN")
	return version[1]
}

type status struct {
	Status    string
	Version   string
	Connected bool `json:"client_connected"`
}

func probe(c *http.Client, base, path, token string) (status, bool) {
	var v status
	req, e := http.NewRequest("GET", base+path, nil)
	if e != nil {
		return v, false
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, e := c.Do(req)
	if e != nil {
		return v, false
	}
	defer res.Body.Close()
	ok := decode(res, &v)
	return v, ok
}
func decode(res *http.Response, v *status) bool {
	if res.StatusCode != 200 {
		return false
	}
	return json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(v) == nil
}

func stationTarget() string {
	addr := strings.TrimSpace(os.Getenv("YAGPT_STATION_ADDR"))
	if addr == "" || strings.ContainsAny(addr, " \t\r\n") {
		return ""
	}
	return "root@" + addr
}

func station(r *report) {
	home, e := os.UserHomeDir()
	if e != nil {
		r.add("station.ssh", false, "нет домашнего каталога")
		return
	}
	if stationTarget() == "" {
		r.add("station.ssh", false, "не задан адрес станции (YAGPT_STATION_ADDR)")
		return
	}
	s, ok := command("ssh", "-F", "/dev/null", "-o", "StrictHostKeyChecking=yes", "-o", "UpdateHostKeys=no", "-o", "UserKnownHostsFile="+filepath.Join(home, ".local/share/station-ssh/known_hosts"), "-o", "GlobalKnownHostsFile=/dev/null", "-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes", "-o", "ForwardAgent=no", "-o", "ClearAllForwardings=yes", "-o", "ConnectTimeout=3", "-i", filepath.Join(home, ".ssh/id_ed25519"), "-p", "2222", stationTarget(), `if /data/opt/etc/yagpt-client/control status >/dev/null 2>&1;then printf '1 ';else printf '0 ';fi; case "$(cat /sys/class/gpio/gpio414/value 2>/dev/null)" in 0) printf 'mute ';;1) printf 'open ';;*) printf 'unknown ';;esac; if grep -q RUNNING /proc/asound/card0/pcm1c/sub0/status && grep -q RUNNING /proc/asound/card0/pcm0c/sub0/status;then printf '1';else printf '0';fi`)
	r.add("station.ssh", ok, "SSH с проверенным ключом хоста")
	if !ok {
		return
	}
	f := strings.Fields(s)
	if len(f) != 3 {
		r.add("station.status", false, "неизвестный ответ")
		return
	}
	r.add("station.service", f[0] == "1", "служба клиента")
	d := map[string]string{"open": "микрофон включён", "mute": "микрофон выключен физически"}
	v, k := d[f[1]]
	r.add("station.mute", k, v)
	r.add("station.capture", f[2] == "1" || f[1] == "mute", "штатные потоки ALSA или физическое отключение")
}
func main() {
	asJSON := flag.Bool("json", false, "вывести JSON")
	ssh := flag.Bool("station", false, "проверить станцию через доверенный SSH")
	flag.Parse()
	r := report{Schema: 1, OK: true}
	sha, ok := command("git", "rev-parse", "--short=12", "HEAD")
	valid := ok && regexp.MustCompile(`^[0-9a-f]{12}$`).MatchString(sha)
	if !valid {
		sha = ""
	}
	r.add("git", valid, sha)
	tag := inspect(&r)
	for _, f := range []string{"state/api-token", "state/device.json", "state/device-tls/server.key"} {
		r.add(f, safeFile(f), "обычный файл владельца с правами 0600")
	}
	// Do not honor proxy env vars and never follow a redirect with credentials.
	c := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	const base = "http://127.0.0.1:18780"
	h, ok := probe(c, base, "/healthz", "")
	v := ""
	if sem.MatchString(h.Version) {
		v = h.Version
	}
	r.add("core.health", ok && h.Status == "ok" && v != "" && tag == v, "версия "+v)
	var st status
	ok = false
	if safeFile("state/api-token") {
		file, e := os.Open("state/api-token")
		if e == nil {
			b, err := io.ReadAll(io.LimitReader(file, 513))
			file.Close()
			if err == nil && len(b) > 0 && len(b) <= 512 {
				st, ok = probe(c, base, "/v1/status", strings.TrimSpace(string(b)))
			}
		}
	}
	r.add("core.ready", ok && st.Status == "ready" && st.Version == v, "авторизованный API")
	r.add("device.online", ok && st.Connected, "по данным ядра")
	if *ssh {
		station(&r)
	}
	if *asJSON {
		json.NewEncoder(os.Stdout).Encode(r)
	} else {
		for _, x := range r.Checks {
			prefix := "OK"
			if !x.OK {
				prefix = "ПРОВЕРИТЬ"
			}
			fmt.Printf("%-10s %-28s %s\n", prefix, x.Name, x.Detail)
		}
	}
	if !r.OK {
		os.Exit(1)
	}
}
